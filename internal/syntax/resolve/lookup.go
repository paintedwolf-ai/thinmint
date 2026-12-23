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
	*query
	asking
	ran    bool // out of a function, whose body runs later
	inner  bool // out of a comprehension, which does not see the names of a class
	global bool // out of a function that says the name lives in the module
	hidden bool // out of a function that does not see the variables around it
	wilds  []*decl
	doubt  []Assumption
}

const undeclared = "nothing declares or supplies this name"

// lookup finds the first meaning of a name, from the inside out.
func (q *query) lookup(a asking) (Identity, bool) {
	c := &climb{query: q, asking: a}
	id, ok := c.meaning(a.at)
	return id.assuming(c.doubt), ok
}

// meaning looks for a name from a node outwards.
func (c *climb) meaning(from syntax.Node) (Identity, bool) {
	id, ok := c.around(from)
	if c.file.textual() {
		return id, ok
	}
	if !ok {
		id, ok = c.shared()
	}
	if !ok {
		id, ok = c.wildcards()
	}
	return id, ok
}

func (id Identity) assuming(more []Assumption) Identity {
	if len(more) > 0 && id.Outcome != Unknown {
		id.Assumed = append(slices.Clone(id.Assumed), more...)
	}
	return id
}

// around looks in the blocks, functions and classes around the name, and in its file.
func (c *climb) around(from syntax.Node) (Identity, bool) {
	f := c.file
	for s := from.Parent(); s.Valid(); from, s = s, s.Parent() {
		part := partOf(s, from)
		if part == syntax.PartAnnotations || c.global && s.Kind() != syntax.Module || c.outside(s, from) {
			continue
		}
		if f.textual() && (s.Kind() == syntax.Module || isNamespace(s)) {
			return c.unit(s)
		}
		if own := f.scopes[s]; own != nil && own.moved[c.name] == language.Module {
			c.global, c.ran = true, true
			continue
		}
		if s.Kind() == syntax.Class {
			if id, ok := c.inClass(s, part); ok {
				return id, true
			}
			if s.Attr(syntax.AttrForm) == "namespace" && f.rules.ImportPath.By == language.Module {
				return Identity{}, false // a module sees nothing of the module around it
			}
		} else if id, ok := c.seen(s, c.visible(s, part)); ok {
			return id, true
		}
		switch s.Kind() {
		case syntax.Function:
			c.ran = true
			c.hidden = c.hidden || f.rules.ScopeNested == language.None
		case syntax.Lambda:
			c.ran = true
			c.hidden = c.hidden || f.rules.ScopeClosure == language.Listed && !captures(s, c.name)
		case syntax.Comprehension:
			clauses := s.All(syntax.PartClauses)
			c.inner = c.inner || len(clauses) == 0 || !within(c.at, clauses[0].One(syntax.PartOver))
		}
	}
	return Identity{}, false
}

// outside reports whether the place is a part of a function that is read where
// the function is declared: the default or type of a parameter, or its result.
func (c *climb) outside(s, from syntax.Node) bool {
	if c.file.rules.ScopeDefaults != language.Around || s.Kind() != syntax.Function && s.Kind() != syntax.Lambda {
		return false
	}
	read := from == s.One(syntax.PartResult) || from.Kind() == syntax.Parameter &&
		(within(c.at, from.One(syntax.PartDefault)) || within(c.at, from.One(syntax.PartType)))
	return read && !slices.ContainsFunc(c.file.named(s, c.name, c.role), func(d *decl) bool { return d.kind == typeParameter })
}

// seen turns what a scope shows into a meaning. If it may show nothing, the
// meaning outside has to be the same.
func (c *climb) seen(s syntax.Node, got sight) (Identity, bool) {
	owns := s.Kind() == syntax.Function || s.Kind() == syntax.Lambda
	if got.spent && owns {
		return unknown(unset), true
	}
	if got.spent || len(got.ds) == 0 {
		return Identity{}, false
	}
	id := c.pick(got.ds, c.asking)
	if s.Kind() == syntax.Module {
		id = c.overtaken(c.file, id, c.file.lastWilds(c.wilds, got.ds), c.name, c.role)
	}
	if !got.maybe {
		return id, true
	}
	if owns {
		return c.provided(id, got.ds), true
	}
	rest := *c
	other, ok := rest.meaning(s)
	if ok || other.Reason != undeclared {
		other.Binding = id.Binding
		return agree([]Identity{id, other}, several), true
	}
	return c.provided(id, got.ds), true
}

// provided records that a name has a meaning only if the code that gives it one ran.
// Nothing else can be meant, since the name has no value otherwise.
func (c *climb) provided(id Identity, ds []*decl) Identity {
	if !id.names() {
		return id
	}
	return id.assuming([]Assumption{{Reason: notRun, Name: ds[0].name, At: ds[0].from}})
}

func (c *climb) inClass(s syntax.Node, part syntax.Part) (Identity, bool) {
	rules := c.file.rules
	got := c.visible(s, part)
	header := part == syntax.PartBases || part == syntax.PartTypeParameters || part == syntax.PartExtends
	switch {
	case s.Attr(syntax.AttrForm) == "namespace":
		if len(got.ds) == 0 {
			got.ds = c.sharedIn(c.top.find(c.file.fullOf(s)))
		}
	case header:
	case len(got.ds) > 0 && got.ds[0].header:
	case rules.ScopeMembers == language.Qualified:
		// The body of a class runs as a block of its own where assigning declares.
		if rules.ScopeAssignment != language.Declares || c.ran || c.inner {
			return Identity{}, false
		}
	case c.ran || len(got.ds) == 0:
		return c.inherits(s)
	}
	return c.seen(s, got)
}

// inherits looks among the members of a class that its body can name.
func (c *climb) inherits(s syntax.Node) (Identity, bool) {
	steps := c.lineage(s)
	if c.file.textual() {
		steps = c.unbound(s)
	}
	ds, open := c.search(steps, c.name, c.role, c.file)
	if len(ds) > 0 {
		return c.among(steps, c.name, c.role, c.at, false), true
	}
	for i, b := range open {
		if id, ok := c.listed(c.file, b.Identity, c.name); ok && i == 0 {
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
func (c *climb) visible(s syntax.Node, part syntax.Part) sight {
	own := c.file.scopes[s]
	if own == nil {
		return sight{}
	}
	for _, w := range own.wilds {
		if c.file.rules.ImportConflict.Value != language.Last || c.ran || w.ranBefore(c.at, s) || shareLoop(w.from, c.at, s) {
			c.wilds = append(c.wilds, w)
		}
	}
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
	switch {
	case c.file.ordered() && len(seen)+len(later) > 0:
		return reaching(append(seen, later...), c.at, s, c.ran)
	case len(seen) == 0 && c.ran:
		return sight{ds: later}
	}
	return sight{ds: seen}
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
func (c *climb) shared() (Identity, bool) {
	for _, s := range c.spaces(c.file) {
		if ds := c.sharedIn(s); len(ds) > 0 {
			return c.pick(ds, c.asking), true
		}
	}
	return Identity{}, false
}

// spaces lists the spaces that a file belongs to, from the inside out.
func (p *Program) spaces(f *file) []*space {
	switch {
	case f.rules.ScopeFiles == language.File:
		return nil
	case f.rules.ImportPath.By == language.Directory:
		return []*space{p.folder(f)}
	case !f.shares():
		return nil
	}
	s := p.top.find(f.packageName())
	out := []*space{s}
	for s != nil && s.outer != nil && f.rules.ScopeFiles != language.Package {
		s = s.outer
		out = append(out, s)
	}
	return out
}

// sharedIn lists what other files declare for a name in a space.
func (c *climb) sharedIn(s *space) []*decl {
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
	return slices.DeleteFunc(slices.Clone(f.final(n, name, r).ds), func(d *decl) bool { return d.kind == imported })
}
