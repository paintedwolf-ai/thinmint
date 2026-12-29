package resolve

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	unset   = "it has no value here"
	removed = "it may have been removed"
)

// sight is what a place can see of the declarations of a name in one scope.
type sight struct {
	ds    []*decl
	maybe bool // it is possible that none of them ran
	early bool // the scope owns the name, and the place is before its declaration
	spent bool // the scope owns the name, and it has no value at the place
}

// ordered reports whether a declaration takes effect when it runs, so that a
// name can mean one thing after another in the same scope.
func (f *file) ordered() bool {
	return f.rules.ScopeLocals == language.Function && f.rules.ScopeRedeclares == language.Reuses
}

// reaching lists the declarations that may have given a name its meaning at a
// place. In straight code that is the last one. Code that runs later sees what
// is left in the end. A place that is not valid means the end of the scope.
func (f *file) reaching(ds []*decl, use, home syntax.Node, later bool) sight {
	var straight, other []*decl
	sure := false
	for _, d := range ds {
		switch {
		case d.header:
			straight, sure = append(straight, d), true
			continue
		case d.elsewhere():
			other = append(other, d)
			continue
		case !later && use.Valid() && !d.ranBefore(use, home):
			if shareLoop(d.from, use, home) && !within(use, d.from) {
				other = append(other, d)
			}
			continue
		case d.conditional(use):
			straight = append(straight, d)
			continue
		}
		if later && use.Valid() && len(straight) > 0 && d.after(use, home) && f.calls().between(straight[len(straight)-1], d) {
			straight, sure = append(straight, d), true
			continue
		}
		straight, sure = append(straight[:0], d), true
	}
	out := sight{ds: append(straight, other...), maybe: !sure}
	if all(out.ds, func(d *decl) bool { return d.kind == removal }) {
		return sight{spent: true}
	}
	return out
}

// after reports whether a function that holds a place may exist before a
// declaration has taken effect.
func (d *decl) after(use, home syntax.Node) bool {
	fn := use
	for n := use; n.Valid() && n != home; n = n.Parent() {
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			fn = n
		}
	}
	return fn.Span().Start < d.ends() || shareLoop(d.from, fn, home)
}

// call is where a call starts, and the first place where it or one that starts
// later ends.
type call struct{ start, least int }

func functionAround(n syntax.Node) syntax.Node {
	for up := n.Parent(); up.Valid(); n, up = up, up.Parent() {
		if up.Kind() == syntax.Function || up.Kind() == syntax.Lambda {
			return up
		}
	}
	return n
}

// callList holds the calls that run in each function, or in the file outside of
// all, by where they start.
type callList map[syntax.Node][]call

// between reports whether the code between two declarations of one scope calls
// something. A function that runs then still sees the first of them.
func (l callList) between(a, b *decl) bool {
	if a.from.Tree() != b.from.Tree() {
		return false
	}
	calls := l[functionAround(b.from)]
	i, _ := slices.BinarySearchFunc(calls, a.ends(), func(c call, from int) int { return cmp.Compare(c.start, from) })
	return i < len(calls) && calls[i].least <= b.ends()
}

func (f *file) isTypingModule(imp syntax.Node) bool {
	if !imp.Valid() || imp.Kind() != syntax.Import {
		return false
	}
	at := imp.One(syntax.PartPath)
	if !at.Valid() {
		return false
	}
	var name string
	switch at.Kind() {
	case syntax.Literal:
		name = at.Literal().Value
	case syntax.Name:
		name = at.Name()
	}
	if name != "typing" && name != "typing_extensions" {
		return false
	}
	return f.externalImport != nil && f.externalImport(imp)
}

// visibleTypingImport finds the single imported declaration of name visible at
// use site at without consulting f.calls (avoiding recursion into listCalls).
// Any local shadowing, multiple declarations, wildcard import, conditional
// import, or post-use import at the same execution level returns nil so the
// decorator conservatively counts as a call.
func (f *file) visibleTypingImport(at syntax.Node, name string) *decl {
	from := at
	ran, inner, global := false, false, false
	for s := from.Parent(); s.Valid(); from, s = s, s.Parent() {
		part := partOf(s, from)
		if part == syntax.PartAnnotations || global && s.Kind() != syntax.Module {
			continue
		}
		if own := f.scopes[s]; own != nil {
			if own.moved[name] == language.Module {
				global, ran = true, true
				continue
			}
			if own.moved[name] == language.Function {
				if s.Kind() == syntax.Function || s.Kind() == syntax.Lambda {
					ran = true
				}
				continue
			}
			if len(own.wilds) > 0 {
				return nil
			}
			sees := true
			if s.Kind() == syntax.Class {
				header := part == syntax.PartBases || part == syntax.PartTypeParameters || part == syntax.PartExtends
				if header || ran || inner {
					sees = false
				}
			}
			if sees {
				if ds := own.named(name); len(ds) > 0 {
					if len(ds) != 1 {
						return nil
					}
					d := ds[0]
					if d.kind != imported || d.elsewhere() || d.conditional(at) {
						return nil
					}
					if !ran && !d.ranBefore(at, s) {
						return nil
					}
					return d
				}
			}
		}
		switch s.Kind() {
		case syntax.Function, syntax.Lambda:
			ran = true
		case syntax.Comprehension:
			clauses := s.All(syntax.PartClauses)
			inner = inner || len(clauses) == 0 || !within(at, clauses[0].One(syntax.PartOver))
		}
	}
	return nil
}

func (f *file) isTypingOverload(ann syntax.Node) bool {
	val := ann.One(syntax.PartValue)
	if !val.Valid() {
		return false
	}
	switch val.Kind() {
	case syntax.Member:
		if val.One(syntax.PartName).Name() != "overload" {
			return false
		}
		obj := val.One(syntax.PartObject)
		if !obj.Valid() || obj.Kind() != syntax.Name {
			return false
		}
		d := f.visibleTypingImport(obj, obj.Name())
		return d != nil && d.from.Attr(syntax.AttrForm) == "whole" && f.isTypingModule(d.from)
	case syntax.Name:
		d := f.visibleTypingImport(val, val.Name())
		if d == nil || d.from.Attr(syntax.AttrForm) != "named" || !f.isTypingModule(d.from) {
			return false
		}
		entry := d.said().Parent()
		if entry.Valid() && entry.Kind() == syntax.Entry {
			if key := entry.One(syntax.PartKey); key.Valid() {
				return key.Name() == "overload"
			}
		}
		return d.name == "overload"
	}
	return false
}

func (f *file) listCalls() callList {
	out := callList{}
	var walk func(n, in syntax.Node)
	walk = func(n, in syntax.Node) {
		span := n.Span()
		switch n.Kind() {
		case syntax.Function, syntax.Lambda:
			for _, part := range n.Parts() {
				scope := in
				if part == syntax.PartBody {
					scope = n
				}
				for _, c := range n.All(part) {
					walk(c, scope)
				}
			}
			return
		case syntax.Annotation:
			if !f.isTypingOverload(n) {
				out[in] = append(out[in], call{span.Start, span.End})
			}
		case syntax.Call:
			name := lastName(n.One(syntax.PartCallee))
			if !slices.Contains(f.rules.ImportCalls, name) {
				out[in] = append(out[in], call{span.Start, span.End})
			}
		}
		for _, c := range n.Children() {
			walk(c, in)
		}
	}
	walk(f.root, f.root)
	for _, calls := range out {
		slices.SortFunc(calls, func(a, b call) int { return cmp.Compare(a.start, b.start) })
		for i := len(calls) - 2; i >= 0; i-- {
			calls[i].least = min(calls[i].least, calls[i+1].least)
		}
	}
	return out
}

// ranBefore reports whether a declaration stands before a place, and not in an
// arm that excludes it.
func (d *decl) ranBefore(use, home syntax.Node) bool {
	if d.from.Kind() == syntax.Loop {
		if within(use, d.from.One(syntax.PartOver)) {
			return false
		}
		if home.Kind() == syntax.Comprehension {
			return true
		}
	}
	return d.ends() <= use.Span().Start && !apart(d.from, use, home)
}

// leaks reports whether a function in a block inside a scope may stand for the
// name outside the block too, as in a script that is not strict.
func (f *file) leaks(name string, s, at syntax.Node) bool {
	return len(f.blocked[name]) > 0 && len(f.imports) == 0 && !f.exporting() && slices.ContainsFunc(f.blocked[name], func(d *decl) bool {
		return within(d.home, s) && d.home != s && !within(at, d.home)
	})
}

// A parameter is bound before the next parameter. Within a pattern, an
// earlier sibling is ready, but the pattern's own default runs first.
func (d *decl) parameterBound(at syntax.Node) bool {
	if d.from.Span().End <= at.Span().Start {
		return true
	}
	name := d.said()
	if name == at {
		return true // lookup of the binding itself
	}
	for n := name; n.Valid() && n != d.from; n = n.Parent() {
		p := n.Parent()
		if p.Kind() == syntax.Pattern && within(at, p) {
			return n.Span().End <= at.Span().Start && !within(at, p.One(syntax.PartValue))
		}
	}
	return false
}

// ends is where a declaration has taken effect.
func (d *decl) ends() int {
	switch d.from.Kind() {
	case syntax.Loop, syntax.Handler, syntax.Arm, syntax.Conversion:
		return d.said().Span().End
	}
	return d.from.Span().End
}

// elsewhere reports whether a function that is not the owner of the name gives
// it a meaning, as global x does.
func (d *decl) elsewhere() bool {
	for n := d.from.Parent(); n.Valid() && n != d.home; n = n.Parent() {
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			return true
		}
	}
	return false
}

func within(n, around syntax.Node) bool {
	if !n.Valid() || !around.Valid() || n.Tree() != around.Tree() {
		return false
	}
	a, b := n.Span(), around.Span()
	return b.Start <= a.Start && a.End <= b.End
}

// shareLoop reports whether a loop around both can run the use after the
// declaration, wherever they stand.
func shareLoop(from, use, home syntax.Node) bool {
	for n := use.Parent(); n.Valid() && n != home; n = n.Parent() {
		if n.Kind() == syntax.Loop && from != n && within(from, n) && !within(use, n.One(syntax.PartOver)) {
			return true
		}
	}
	return false
}

// apart reports whether two places are in arms of which only one runs.
func apart(from, use, home syntax.Node) bool {
	if shareLoop(from, use, home) {
		return false
	}
	for n := use; n.Valid() && n != home; n = n.Parent() {
		if branch := n.Parent(); n.Kind() == syntax.Arm && !within(from, n) && within(from, branch) {
			return !branch.Has(syntax.IsFalls) && slices.ContainsFunc(branch.All(syntax.PartArms), func(a syntax.Node) bool {
				return within(from, a.One(syntax.PartBody))
			})
		}
	}
	return false
}

// conditional reports whether a declaration may not have taken effect where its
// name is used, or in the end if the place is not valid.
func (d *decl) conditional(use syntax.Node) bool {
	for n := d.from; n.Valid() && n != d.home; n = n.Parent() {
		switch n.Kind() {
		case syntax.Try:
			if !together(d.from, use, n) {
				return true
			}
		case syntax.Arm, syntax.Branch, syntax.Loop, syntax.Handler, syntax.Resource, syntax.Comprehension:
			if !within(use, n) {
				return true
			}
		case syntax.OperatorNode:
			short := []syntax.Operator{syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce}
			if ops := n.Ops(); len(ops) > 0 && slices.Contains(short, ops[0]) && !within(use, n) {
				return true
			}
		}
	}
	return false
}

// together reports whether two places are in the same part of a try.
func together(a, b, try syntax.Node) bool {
	return slices.ContainsFunc(try.Children(), func(part syntax.Node) bool { return within(a, part) && within(b, part) })
}

// lastWilds lists the wildcard imports that ran after the declarations that a
// place sees, where the later one wins.
func (f *file) lastWilds(wilds, seen []*decl) []*decl {
	if f.rules.ImportConflict != language.Last || len(seen) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(wilds), func(w *decl) bool {
		return slices.ContainsFunc(seen, func(d *decl) bool { return !d.elsewhere() && d.ends() > w.from.Span().Start })
	})
}

// runsBetween reports whether a module-level import or call runs between an
// earlier declaration and the last one at module level.
func (f *file) runsBetween(ds []*decl) bool {
	ds = runtimeBindings(ds)
	if len(ds) < 2 {
		return false
	}
	var first, last *decl
	for _, d := range ds {
		if d.elsewhere() || d.from.Tree() != f.tree {
			continue
		}
		if first == nil || d.ends() < first.ends() {
			first = d
		}
		if last == nil || d.ends() > last.ends() {
			last = d
		}
	}
	if first == nil || first.ends() == last.ends() {
		return false
	}
	if f.calls().between(first, last) {
		return true
	}
	firstEnd, lastEnd := first.ends(), last.ends()
	for _, imp := range f.imports {
		if imp.from.Tree() != f.tree {
			continue
		}
		span := imp.from.Span()
		if span.Start >= firstEnd && span.End <= lastEnd && functionAround(imp.from) == f.root {
			return true
		}
	}
	return false
}

// final is what a scope holds for a name once all of it has run.
func (f *file) final(n syntax.Node, name string, r role) sight {
	own := f.scopes[n]
	if own == nil {
		return sight{}
	}
	var ds []*decl
	for _, d := range own.named(name) {
		if f.holds(d, r) {
			ds = append(ds, d)
		}
	}
	if len(ds) == 0 || !f.ordered() {
		return sight{ds: ds}
	}
	if r != typeSpace {
		if kept := runtimeBindings(ds); len(kept) > 0 {
			ds = kept
		}
	}
	return f.reaching(ds, syntax.Node{}, n, true)
}

// overtaken settles a name that a scope declares and a later wildcard import
// may supply as well.
func (q *importing) overtaken(f *file, id Identity, wilds []*decl, name string, r role, sure bool) Identity {
	if len(wilds) == 0 {
		return id
	}
	other := q.supplied(f, wilds, name, r, syntax.Node{})
	switch {
	case other.sure:
		return other.id
	case other.ok:
		return agree([]Identity{id, other.id}, several)
	case len(other.open) > 0:
		return q.later(other.open, id, name, sure)
	}
	return id
}

func bareBinding(d *decl) bool {
	return d.kind == variable && d.from.Kind() == syntax.Binding && len(d.from.All(syntax.PartValues)) == 0
}

// An annotation alone writes neither a module name nor a class member.
func runtimeBindings(ds []*decl) []*decl {
	var out []*decl
	for i, d := range ds {
		if !bareBinding(d) && !(d.kind == field && !d.value().Valid()) {
			out = selectDecl(out, ds, i)
		}
	}
	return out
}

// Rebindings lists functions and classes with competing definitions in an
// ordered namespace. True means the binding was displaced, false means uncertain.
func (s *linkedState) Rebindings(root syntax.Node) map[syntax.Node]bool {
	f := s.files[root.Tree().Path()]
	if f == nil || !f.ordered() {
		return nil
	}
	var out map[syntax.Node]bool
	var aliases map[Binding]syntax.Node
	for owner, scope := range f.scopes {
		if owner != root && (!owner.Valid() || owner.Kind() != syntax.Class) {
			continue
		}
		known := !f.tree.HasLoss() && !f.dynamic(owner) && len(scope.wilds) == 0
		for name, ds := range scope.groups {
			if len(ds) < 2 || !slices.ContainsFunc(ds, func(d *decl) bool { return d.kind == function || d.kind == class }) {
				continue
			}
			ds = runtimeBindings(ds)
			if len(ds) < 2 {
				continue
			}
			if aliases == nil {
				aliases = firstReferences(f)
			}
			saved := aliases[Binding{Scope: owner, Name: name}]
			end := f.reaching(ds, syntax.Node{}, owner, true)
			replaced := known && end.spent && !saved.Valid()
			var kept syntax.Node
			if known && !end.maybe && len(end.ds) == 1 {
				last := end.ds[0]
				// Assignments and decorators can return the original object.
				switch last.kind {
				case function, class:
					if len(last.node().All(syntax.PartAnnotations)) == 0 {
						kept, replaced = last.node(), true
					}
				case variable, field:
					v := last.value()
					replaced = last.via == nil && v.Valid() && v.Kind() == syntax.Literal
				}
				if saved.Valid() && !last.ranBefore(saved, owner) {
					replaced = false
				}
			}
			for _, d := range ds {
				if d.kind != function && d.kind != class || d.node() == kept {
					continue
				}
				if out == nil {
					out = make(map[syntax.Node]bool)
				}
				out[d.node()] = replaced
			}
		}
	}
	return out
}

// A value read before replacement can expose the original under another name.
// Walk the file once, only if a namespace has competing runtime bindings.
func firstReferences(f *file) map[Binding]syntax.Node {
	first := map[Binding]syntax.Node{}
	retain := func(owner, n syntax.Node) {
		s := f.scopes[owner]
		if s == nil || len(s.named(n.Name())) < 2 {
			return
		}
		b := Binding{Scope: owner, Name: n.Name()}
		if prev := first[b]; !prev.Valid() || prev.Span().Start > n.Span().Start {
			first[b] = n
		}
	}
	var walk func(syntax.Node, syntax.Node)
	walk = func(n, owner syntax.Node) {
		switch n.Kind() {
		case syntax.Import:
			return
		case syntax.Name:
			up := n.Parent()
			if f.saidAt(n) != nil || up.Has(syntax.IsRemoves) ||
				up.Kind() == syntax.Member && up.One(syntax.PartName) == n ||
				up.Kind() == syntax.Call && up.One(syntax.PartCallee) == n {
				return
			}
			retain(owner, n)
			if owner != f.root {
				// A class body can read the module unless its own binding shadows it.
				if s := f.scopes[owner]; s != nil {
					ds := s.named(n.Name())
					if len(ds) == 1 {
						local := f.reaching(runtimeBindings(ds), n, owner, false)
						if !local.maybe && len(local.ds) == 1 {
							return
						}
					}
				}
				retain(f.root, n)
			}
			return
		case syntax.Class, syntax.Function, syntax.Lambda:
			for _, part := range n.Parts() {
				if part == syntax.PartBody {
					continue
				}
				scope := owner
				if part == syntax.PartMembers {
					scope = n
				}
				for _, child := range n.All(part) {
					walk(child, scope)
				}
			}
			return
		}
		for _, child := range n.Children() {
			walk(child, owner)
		}
	}
	walk(f.root, f.root)
	return first
}
