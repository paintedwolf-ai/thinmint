package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// asking is one bare name at one place.
type asking struct {
	file *file
	name string
	at   syntax.Node
	role role
}

// climb is a lookup on its way from the place outwards.
type climb struct {
	asking
	ran    bool // out of a function, whose body runs later
	hidden bool // out of a function that does not see the variables around it
	wilds  []*decl
	doubt  []Assumption
}

const undeclared = "nothing declares or supplies this name"

// lookup finds the first meaning of a name, from the inside out.
func (q *query) lookup(a asking) (Identity, bool) {
	c := &climb{asking: a}
	id, ok := q.around(c)
	if !ok {
		id, ok = q.shared(c)
	}
	if !ok {
		id, ok = q.wildcards(c)
	}
	return id.assuming(c.doubt), ok
}

func (id Identity) assuming(more []Assumption) Identity {
	if len(more) > 0 && id.Outcome != Unknown {
		id.Assumed = append(slices.Clone(id.Assumed), more...)
	}
	return id
}

// around looks in the blocks, functions and classes around the name, and in its file.
func (q *query) around(c *climb) (Identity, bool) {
	f := c.file
	from := c.at
	for s := from.Parent(); s.Valid(); from, s = s, s.Parent() {
		part := partOf(s, from)
		if part == syntax.PartAnnotations {
			continue
		}
		if s.Kind() == syntax.Class {
			if id, ok := q.inClass(c, s, part); ok {
				return id, true
			}
			if s.Attr(syntax.AttrForm) == "namespace" && f.rules.ImportPath.By == language.Module {
				return Identity{}, false // a module sees nothing of the module around it
			}
		} else if ds := c.visible(s, part); len(ds) > 0 {
			return q.pick(ds, c.asking), true
		}
		switch s.Kind() {
		case syntax.Function:
			c.ran = true
			c.hidden = c.hidden || f.rules.ScopeNested == language.None
		case syntax.Lambda:
			c.ran = true
			c.hidden = c.hidden || f.rules.ScopeClosure == language.Listed && !captures(s, c.name)
		}
	}
	return Identity{}, false
}

// inClass looks among the names of a class around the place.
func (q *query) inClass(c *climb, s syntax.Node, part syntax.Part) (Identity, bool) {
	rules := c.file.rules
	ds := c.visible(s, part)
	header := part == syntax.PartBases || part == syntax.PartTypeParameters || part == syntax.PartExtends
	switch {
	case s.Attr(syntax.AttrForm) == "namespace":
		if len(ds) == 0 {
			ds = q.sharedIn(c, q.top.find(c.file.fullOf(s)))
		}
	case header:
	case len(ds) > 0 && ds[0].header:
	case rules.ScopeMembers == language.Qualified:
		// The body of a class runs as a block of its own where assigning declares.
		if rules.ScopeAssignment != language.Declares || c.ran {
			return Identity{}, false
		}
	case c.ran || len(ds) == 0:
		return q.inherits(c, s)
	}
	if len(ds) == 0 {
		return Identity{}, false
	}
	return q.pick(ds, c.asking), true
}

// inherits looks among the members of a class that its body can name.
func (q *query) inherits(c *climb, s syntax.Node) (Identity, bool) {
	ds, open := q.search(q.lineage(s), c.name, c.role)
	if len(ds) > 0 {
		return q.among(q.lineage(s), c.name, c.role, c.at), true
	}
	for i, b := range open {
		if id, ok := q.listed(c.file, b.Identity, c.name); ok && i == 0 {
			return id, true
		}
		c.doubt = append(c.doubt, Assumption{Reason: "a base that is not known in full does not declare it", Name: c.name, At: b.At})
	}
	return Identity{}, false
}

// partOf is the part of a node that holds a child, where it decides which names
// the child sees.
func partOf(n, child syntax.Node) syntax.Part {
	var parts []syntax.Part
	switch n.Kind() {
	case syntax.Class:
		parts = []syntax.Part{syntax.PartAnnotations, syntax.PartBases, syntax.PartExtends, syntax.PartTypeParameters}
	case syntax.Function, syntax.Field:
		parts = []syntax.Part{syntax.PartAnnotations}
	case syntax.Loop:
		parts = []syntax.Part{syntax.PartOver}
	}
	for _, p := range parts {
		if slices.Contains(n.All(p), child) {
			return p
		}
	}
	return ""
}

// visible lists the declarations of a name in one node that the place can see.
func (c *climb) visible(s syntax.Node, part syntax.Part) []*decl {
	own := c.file.scopes[s]
	if own == nil {
		return nil
	}
	c.wilds = append(c.wilds, own.wilds...)
	var seen, later []*decl
	for _, d := range own.of(c.file, c.name) {
		if !c.file.holds(d, c.role) || c.covered(s, d) || part == syntax.PartOver && d.from == s {
			continue
		}
		if s.Kind() == syntax.Class && part != "" && !d.header {
			continue
		}
		if c.file.before(d, c.at, s) {
			seen = append(seen, d)
		} else if slices.Contains(c.file.rules.ScopeHoists.Later, hoisted[d.kind]) {
			later = append(later, d)
		}
	}
	if len(seen) == 0 && c.ran {
		return later
	}
	return seen
}

// of lists what a node declares for a name, also where case does not matter.
func (s *scope) of(f *file, name string) []*decl {
	ds := s.names[name]
	if len(ds) == 0 && len(f.rules.NameCase) > 0 {
		ds = s.names["\x00"+strings.ToLower(name)]
	}
	return ds
}

// covered reports whether a function between the place and the declaration
// does not see its variables.
func (c *climb) covered(s syntax.Node, d *decl) bool {
	if !c.hidden || d.kind != variable && d.kind != parameter {
		return false
	}
	if s.Kind() == syntax.Module || s.Kind() == syntax.Class {
		return c.file.rules.ScopeLocals == language.Function
	}
	return true
}

func captures(lambda syntax.Node, name string) bool {
	return lambda.Attr(syntax.AttrOthers) != "" || slices.ContainsFunc(lambda.All(syntax.PartCaptures), func(e syntax.Node) bool {
		v := e.One(syntax.PartValue)
		return v.Valid() && v.Name() == name
	})
}

var hoisted = map[declKind]language.Choice{
	variable: language.Bindings, constant: language.Constants, field: language.Bindings,
	function: language.Functions, class: language.Types, imported: language.Imports,
}

// before reports whether a declaration has its effect where a name is used.
// Where a function owns its locals, a name has one meaning in all of it.
func (f *file) before(d *decl, use, s syntax.Node) bool {
	if d.header || f.rules.ScopeLocals == language.Function && f.rules.NameCalls != language.Yes ||
		slices.Contains(f.hoists(s), hoisted[d.kind]) {
		return true
	}
	at, declared := use.Span().Start, d.from.Span()
	switch d.from.Kind() {
	case syntax.Function, syntax.Class:
		return declared.Start <= at
	case syntax.Binding, syntax.Import:
		if f.rules.ScopeAssignment == language.Declares {
			return d.node.Span().Start <= at
		}
		return declared.End <= at
	}
	return true
}

func (f *file) hoists(s syntax.Node) []language.Choice {
	h := &f.rules.ScopeHoists
	switch s.Kind() {
	case syntax.Module:
		return h.Module
	case syntax.Class:
		if s.Attr(syntax.AttrForm) == "namespace" {
			return h.Module
		}
		return h.Class
	case syntax.Function, syntax.Lambda:
		return h.Function
	}
	return h.Block
}

// shared looks among the names that other files give to the same package.
func (q *query) shared(c *climb) (Identity, bool) {
	for _, s := range q.spaces(c.file) {
		if ds := q.sharedIn(c, s); len(ds) > 0 {
			return q.pick(ds, c.asking), true
		}
	}
	return Identity{}, false
}

// spaces lists the spaces that a file belongs to, from the inside out.
func (q *query) spaces(f *file) []*space {
	switch {
	case f.rules.ScopeFiles == language.File:
		return nil
	case f.rules.ImportPath.By == language.Directory:
		return []*space{q.folder(f)}
	case !f.shares():
		return nil
	}
	s := q.top.find(f.packageName())
	out := []*space{s}
	for s != nil && s.outer != nil && f.rules.ScopeFiles != language.Package {
		s = s.outer
		out = append(out, s)
	}
	return out
}

// sharedIn lists what other files declare for a name in a space.
func (q *query) sharedIn(c *climb, s *space) []*decl {
	if s == nil {
		return nil
	}
	var out []*decl
	for _, p := range s.parts {
		if p.file == c.file || !c.file.sees(p.file) {
			continue
		}
		for _, d := range p.file.named(p.node, c.name, c.role) {
			if d.kind != variable || p.file.rules.ScopeLocals == language.Block {
				out = append(out, d)
			}
		}
	}
	return out
}

// named lists what a node itself declares for a name, apart from imports.
func (f *file) named(n syntax.Node, name string, r role) []*decl {
	own := f.scopes[n]
	if own == nil {
		return nil
	}
	var out []*decl
	for _, d := range own.of(f, name) {
		if d.kind != imported && f.holds(d, r) {
			out = append(out, d)
		}
	}
	return out
}
