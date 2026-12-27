package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// asking is one bare name at one place.
type asking struct {
	file    *file
	name    string
	at      syntax.Node
	role    role
	pattern bool
}

// climb is a lookup on its way from the place outwards.
type climb struct {
	*naming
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
func (q *naming) lookup(a asking) (Identity, bool) {
	c := &climb{naming: q, asking: a}
	id, ok := c.meaning(a.at)
	return id.assuming(c.doubt), ok
}

// meaning looks for a name from a node outwards.
func (c *climb) meaning(from syntax.Node) (Identity, bool) {
	id, ok := c.around(from)
	if !ok {
		id, ok = c.shared()
	}
	if !ok {
		id, ok = c.wildcards()
	}
	return id, ok
}

// around looks in the blocks, functions and classes around the name, and in its file.
func (c *climb) around(from syntax.Node) (Identity, bool) {
	f := c.file
	for s := from.Parent(); s.Valid(); from, s = s, s.Parent() {
		part := partOf(s, from)
		if part == syntax.PartAnnotations || c.global && s.Kind() != syntax.Module || c.outside(s, from) {
			continue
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
				if id, ok := c.starred(s); ok {
					return id, true
				}
				return Identity{}, false // a module sees nothing of the module around it
			}
		} else if id, ok := c.seen(s, c.visible(s, part)); ok {
			return id, true
		}
		if id, ok := c.starred(s); ok {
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
	if got.early {
		return unknown(unset), true
	}
	if got.spent || len(got.ds) == 0 {
		return Identity{}, false
	}
	id := c.pick(got.ds, c.asking)
	if c.file.leaks(c.name, s, c.at) {
		return Identity{Reason: several, Binding: id.Binding, Candidates: []syntax.Node{got.ds[0].node}}, true
	}
	if s.Kind() == syntax.Module {
		id = c.importing.overtaken(c.file, id, c.file.lastWilds(c.wilds, got.ds), c.name, c.role, !got.maybe)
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
	return id.assuming([]Assumption{{Reason: CodeRan, Name: ds[0].name, At: ds[0].from}})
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
	ds, open := c.kinship.search(c.kinship.lineage(s), c.name, c.role, c.file)
	if len(ds) > 0 {
		return c.kinship.among(c.kinship.lineage(s), c.name, c.role, c.at, false), true
	}
	for i, b := range open {
		if id, ok := c.listed(c.file, b.Identity, c.name); ok && i == 0 {
			return id, true
		}
		c.doubt = append(c.doubt, Assumption{Reason: BaseLacks, Name: c.name, At: b.At})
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
	early, inDefault := false, c.inDefault(s)
	for _, d := range own.of(c.file, c.name) {
		if d.from == c.at || !c.file.holds(d, c.role) || c.covered(s, d) || part == syntax.PartOver && d.from == s || inDefault && !d.header {
			continue
		}
		if s.Kind() == syntax.Class && part != "" && !d.header {
			continue
		}
		// A pattern can test an existing constant but cannot declare one.
		if c.pattern && d.compares {
			continue
		}
		if _, constant := c.compared(c.file, d); constant {
			continue
		}
		if inDefault && d.kind == parameter && d.from.Span().End > c.at.Span().Start {
			early = early || len(c.file.rules.ScopeHoists.Owns) > 0
			continue // a parameter that comes later
		}
		// A name that is hoisted without its value belongs to the scope and has none yet.
		owned := !c.ran && c.role != typeSpace && slices.Contains(c.file.rules.ScopeHoists.Owns, hoisted[d.kind])
		ahead := s.Kind() != syntax.Class && c.at.Span().End <= d.from.Span().Start && !shareLoop(d.from, c.at, s)
		if owned && (ahead || !c.file.before(d, c.at, s) || otherArm(s, d.from, c.at)) {
			early = true
		} else if c.file.before(d, c.at, s) {
			seen = append(seen, d)
		} else if slices.Contains(c.file.rules.ScopeHoists.Later, hoisted[d.kind]) {
			later = append(later, d)
		}
	}
	if early && len(seen) == 0 {
		return sight{early: true}
	}
	if n := len(seen); n > 1 && seen[n-1].macro {
		seen = live(seen, c.file)
	}
	switch {
	case c.file.ordered() && len(seen)+len(later) > 0:
		return c.file.reaching(append(seen, later...), c.at, s, c.ran)
	case len(seen) == 0 && c.ran:
		return sight{ds: later}
	}
	return sight{ds: seen}
}

// inDefault reports whether the place is in the default of a parameter of a
// function, which sees no name of the body.
func (c *climb) inDefault(s syntax.Node) bool {
	return (s.Kind() == syntax.Function || s.Kind() == syntax.Lambda) && slices.ContainsFunc(s.All(syntax.PartParameters), func(p syntax.Node) bool {
		return within(c.at, p.One(syntax.PartDefault))
	})
}

// compared is the constant that a bare name in a pattern stands for. The name
// declares something only if there is none.
func (q *naming) compared(f *file, d *decl) (Identity, bool) {
	if !d.compares || f.rules.PatternName != language.Constant || q == nil {
		return Identity{}, false
	}
	id, ok := q.lookup(asking{file: f, name: d.name, at: d.from, role: valueSpace, pattern: true})
	switch {
	case !ok:
		return Identity{}, false
	case id.Outcome == External:
		return id, true
	case id.Outcome != Definite:
		return Identity{}, false
	}
	in := id.Decl.Parent()
	return id, id.Decl.Kind() == syntax.Class || in.Valid() && in.Kind() == syntax.Binding && in.Has(syntax.IsConstant)
}

// otherArm reports whether two places are in different arms of a branch.
func otherArm(branch, a, b syntax.Node) bool {
	return branch.Kind() == syntax.Branch && !slices.ContainsFunc(branch.All(syntax.PartArms), func(arm syntax.Node) bool { return within(a, arm) && within(b, arm) })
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
	if d.macro || d.from.Kind() == syntax.Branch && d.from.Has(syntax.IsBindsAfter) {
		return d.from.Span().End <= use.Span().Start
	}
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
		if f.rules.ScopeHoists.Itself {
			return d.node.Span().End <= at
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
