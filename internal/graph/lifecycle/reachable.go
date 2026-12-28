package lifecycle

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// farthest is how many functions or names the search for a caller goes through
// before it conservatively assumes a test object can reach the place.
const farthest = 200

// carrierIndex is built once per carriers search to avoid repeated whole-project
// source scans per distinct spelling while tracking aliased imports via the
// authoritative resolver.
type carrierIndex struct {
	uses    map[string][]syntax.Node // non-import Name uses (or enclosing Member) by spelling
	aliases map[syntax.Node][]string // imported alias local names per resolved declaration
}

// carriers finds which objects in the code can be a test as the runner sees it.
// Its members have common names, so the name of a member says nothing.
type carriers struct {
	*project
	by          *frameworks.MarkReaders
	surface     string
	trees       []*syntax.Tree
	values      []string // the names under which the runner supplies one
	conventions []provision
	loads       map[*syntax.Tree]bool
	idx         *carrierIndex
	places      *places
}

func newCarriers(p *project, by *frameworks.MarkReaders, surface string, trees []*syntax.Tree) *carriers {
	c := &carriers{project: p, by: by, surface: surface, trees: trees, loads: map[*syntax.Tree]bool{}}
	for _, m := range p.Registrations(surface) {
		row, _ := m.Lifecycle(frameworks.Call{})
		if row == nil {
			continue
		}
		if slices.Contains(by.Objects, row.Provides) {
			c.values = append(c.values, m.From[0].Name)
		}
		if row.Convention != nil && row.Through == "parameter" && row.Matched == "name" {
			c.conventions = append(c.conventions, newProvision(m, row))
		}
	}
	return c
}

// carries reports whether an object can be a test. If its type does not say so,
// it can be where the runner calls the code, or where such code hands one on.
func (c *carriers) carries(n syntax.Node) bool {
	if !n.Valid() {
		return true
	}
	if is, known := c.typed(n); known {
		return is
	}
	seen := map[any]bool{}
	return c.reached(n, seen) || c.kept(n, seen) || c.setBy().any
}

// hands reports whether a value that code passes on can be a test or hold one.
func (c *carriers) hands(n syntax.Node, seen map[any]bool) bool {
	if _, constant := c.text(n); constant || n.Kind() == syntax.Literal {
		return false
	}
	is, _ := c.typed(n)
	return is || c.reached(n, seen)
}

func (c *carriers) typed(n syntax.Node) (is, known bool) {
	id := c.Type(n)
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class {
		is = id.Outcome == resolve.External && isCarrierObject(c.by, id)
		return is, is
	}
	_, outside, _ := c.Lineage(id.Decl)
	is = slices.ContainsFunc(outside, func(b resolve.Base) bool { return isCarrierObject(c.by, b.Identity) })
	return is, is || len(outside) == 0
}

func isCarrierObject(by *frameworks.MarkReaders, id resolve.Identity) bool {
	return slices.ContainsFunc(by.Objects, func(name string) bool { return is(id, name) })
}

// reached reports whether the runner calls the code around a place, or code
// that does and has a test hands one to it.
func (c *carriers) reached(n syntax.Node, seen map[any]bool) bool {
	if c.loaded(n.Tree()) {
		return true
	}
	for ; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Function && slices.ContainsFunc(n.All(syntax.PartParameters), func(p syntax.Node) bool { return c.given(n, p) }) {
			return true
		}
		if (n.Kind() == syntax.Function || n.Kind() == syntax.Class) && c.handed(n, seen) {
			return true
		}
	}
	return false
}

// given reports whether a parameter of fn has a test by its type, or by its
// framework-supplied name when the runner can invoke fn with fixtures.
func (c *carriers) given(fn, p syntax.Node) bool {
	if slices.Contains(c.values, parameterName(p)) && c.receivesFixtures(fn) {
		return true
	}
	target := p.One(syntax.PartTarget)
	if !target.Valid() {
		return false
	}
	is, _ := c.typed(target)
	return is
}

// receivesFixtures reports whether fn is eligible to receive runner-injected
// fixture parameters by name: it carries a fixture/test-injection annotation
// (or an unresolved annotation that cannot be ruled out), or matches a
// fixture-injecting test convention.
func (c *carriers) receivesFixtures(fn syntax.Node) bool {
	for _, a := range fn.All(syntax.PartAnnotations) {
		if a.Kind() != syntax.Annotation {
			continue
		}
		name := a.One(syntax.PartValue)
		if name.Kind() == syntax.Call {
			name = name.One(syntax.PartCallee)
		}
		if !name.Valid() {
			continue
		}
		id := c.Identity(name)
		if m, ok := c.Row(c.surface, id); ok {
			if m, ok = m.By("annotation"); ok {
				if row, _ := m.Lifecycle(frameworks.Call{}); row != nil && row.Through == "parameter" && row.Matched == "name" {
					return true
				}
			}
			continue
		}
		if id.Outcome == resolve.Unknown {
			return true
		}
	}
	in := enclosing(fn)
	for _, conv := range c.conventions {
		if !conv.row.Convention.Fits(conv.origin.Name, fn.Name()) || c.inConvention(fn.Tree().Path(), conv) == no {
			continue
		}
		switch conv.row.Convention.Kind {
		case "function":
			if in.Valid() && in.Kind() == syntax.Module {
				return true
			}
		case "member":
			if in.Valid() && in.Kind() == syntax.Class {
				return true
			}
		}
	}
	return false
}

// loaded reports whether the runner loads a file by its name, or finds one of
// its hooks in it.
func (c *carriers) loaded(t *syntax.Tree) bool {
	out, ok := c.loads[t]
	if !ok {
		out = slices.Contains(c.by.Files, path.Base(t.Path())) || c.by.Hooks != "" && hasHookPrefix(t.Root(), c.by.Hooks)
		c.loads[t] = out
	}
	return out
}

func hasHookPrefix(n syntax.Node, prefix string) bool {
	return n.Kind() == syntax.Function && strings.HasPrefix(n.Name(), prefix) ||
		slices.ContainsFunc(n.Children(), func(child syntax.Node) bool { return hasHookPrefix(child, prefix) })
}

// handed reports whether some code hands a test to a function or class. It
// checks both the declaration's own spelling and any imported aliases, using
// resolved identity to exclude unrelated same-named declarations while keeping
// unresolved uses conservatively open.
func (c *carriers) handed(declaration syntax.Node, seen map[any]bool) bool {
	if seen[declaration] || declaration.Name() == "" {
		return false
	}
	seen[declaration] = true
	if len(seen) > farthest {
		return true // cutoff: cannot rule out a caller handing a test object
	}
	idx := c.index()
	names := append([]string{declaration.Name()}, idx.aliases[declaration]...)
	for _, name := range names {
		for _, use := range idx.uses[name] {
			if use == declaration {
				continue
			}
			id := c.Identity(use)
			if id.Outcome == resolve.External || (id.Outcome == resolve.Definite && id.Decl != declaration) {
				continue
			}
			if up := use.Parent(); up.Kind() == syntax.Call && up.One(syntax.PartCallee) == use {
				if slices.ContainsFunc(up.All(syntax.PartArguments), func(a syntax.Node) bool { return c.hands(argumentValue(a), seen) }) {
					return true
				}
				continue
			}
			if up := use.Parent(); up.Kind() == syntax.Binding && slices.Contains(up.All(syntax.PartValues), use) {
				for _, target := range up.All(syntax.PartTargets) {
					if target.Kind() == syntax.Name && target.Name() != "" && c.handed(target, seen) {
						return true
					}
				}
			}
			if c.reached(use, seen) { // who gets the function calls it
				return true
			}
		}
	}
	return false
}

// index builds the single-pass use and aliased-import index across c.trees.
func (c *carriers) index() *carrierIndex {
	if c.idx != nil {
		return c.idx
	}
	idx := &carrierIndex{
		uses:    map[string][]syntax.Node{},
		aliases: map[syntax.Node][]string{},
	}
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Import {
			for _, entry := range n.All(syntax.PartNames) {
				if value := entry.One(syntax.PartValue); value.Valid() && value.Kind() != syntax.Import {
					if id := c.Identity(value); id.Outcome == resolve.Definite && id.Decl.Valid() {
						if local := value.Name(); local != "" && local != id.Decl.Name() && !slices.Contains(idx.aliases[id.Decl], local) {
							idx.aliases[id.Decl] = append(idx.aliases[id.Decl], local)
						}
					}
				}
			}
			return
		}
		if n.Kind() == syntax.Binding {
			targets, values := n.All(syntax.PartTargets), n.All(syntax.PartValues)
			if len(targets) == 1 && len(values) == 1 && targets[0].Kind() == syntax.Name {
				if id := c.Identity(values[0]); id.Outcome == resolve.Definite && id.Decl.Valid() {
					if local := targets[0].Name(); local != "" && local != id.Decl.Name() && !slices.Contains(idx.aliases[id.Decl], local) {
						idx.aliases[id.Decl] = append(idx.aliases[id.Decl], local)
					}
				}
			}
		}
		if n.Kind() == syntax.Name {
			if name := n.Name(); name != "" {
				use := n
				if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
					use = up
				}
				idx.uses[name] = append(idx.uses[name], use)
			}
		}
		for _, child := range n.Children() {
			walk(child)
		}
	}
	for _, t := range c.trees {
		walk(t.Root())
	}
	c.idx = idx
	return idx
}

// kept reports whether an object comes from a place where some code keeps a test:
// a member, a variable outside the function, or something that one of them holds.
func (c *carriers) kept(n syntax.Node, seen map[any]bool) bool {
	switch n.Kind() {
	case syntax.Literal, syntax.Lambda:
		return false
	case syntax.Member:
		return c.keeps(n.One(syntax.PartName).Name(), seen) || c.kept(n.One(syntax.PartObject), seen)
	case syntax.Name:
		fn := functionOf(n)
		if fn.Valid() && parameterNamed(fn.All(syntax.PartParameters), n.Name()).Valid() {
			return false // who calls the function decides
		}
		if from := boundTo(fn, n.Name()); from != nil && !fromOutside(fn, n.Name()) {
			return slices.ContainsFunc(from, func(v syntax.Node) bool { return c.keptOnce(v, seen) })
		}
		return c.keeps(n.Name(), seen)
	case syntax.Call:
		if id := c.Identity(n.One(syntax.PartCallee)); id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Function && c.keptOnce(id.Decl.One(syntax.PartBody), seen) {
			return true
		}
	}
	return slices.ContainsFunc(n.Children(), func(child syntax.Node) bool { return c.kept(child, seen) })
}

func (c *carriers) keptOnce(n syntax.Node, seen map[any]bool) bool {
	if !n.Valid() || seen[n] {
		return false
	}
	seen[n] = true
	return c.kept(n, seen)
}

// keeps reports whether code puts something that can be a test under a name, or
// into what has the name.
func (c *carriers) keeps(name string, seen map[any]bool) bool {
	if seen[name] || name == "" {
		return false
	}
	seen[name] = true
	if len(seen) > farthest {
		return true // cutoff: cannot rule out storage of a test object
	}
	return slices.Contains(c.setBy().names, name) || slices.ContainsFunc(c.index().uses[name], func(use syntax.Node) bool {
		if fn := functionOf(use); use.Kind() == syntax.Name && fn.Valid() && parameterNamed(fn.All(syntax.PartParameters), name).Valid() {
			return false
		}
		return slices.ContainsFunc(putInto(use), func(v syntax.Node) bool { return c.hands(argumentValue(v), seen) })
	})
}

// places are the members that the runner's code gives something that can be a test
// by a function that is told the name, or dynamic calls that pass a test object
// to an unresolved non-member callee.
type places struct {
	names []string
	any   bool // a dynamic name or unresolved non-member transfer can reach any target
}

func (c *carriers) setBy() *places {
	if c.places != nil {
		return c.places
	}
	c.places = &places{}
	var find func(syntax.Node)
	find = func(n syntax.Node) {
		if n.Kind() == syntax.Call {
			if isMemberSetter(c.project, n) {
				args := n.All(syntax.PartArguments)
				if len(args) != 3 {
					c.places.any = true
				} else if c.hands(argumentValue(args[2]), map[any]bool{}) {
					name, constant := c.text(argumentValue(args[1]))
					c.places.names, c.places.any = append(c.places.names, name), c.places.any || !constant
				}
			} else if !c.places.any {
				callee := n.One(syntax.PartCallee)
				if callee.Valid() && callee.Kind() != syntax.Member {
					resolvedTarget := false
					if callee.Kind() == syntax.Name {
						id := c.Identity(callee)
						resolvedTarget = id.Outcome == resolve.External ||
							(id.Outcome == resolve.Definite && (id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Class))
					}
					if !resolvedTarget && slices.ContainsFunc(n.All(syntax.PartArguments), func(a syntax.Node) bool { return c.hands(argumentValue(a), map[any]bool{}) }) {
						c.places.any = true
					}
				}
			}
		}
		for _, child := range n.Children() {
			find(child)
		}
	}
	var findInEligible func(syntax.Node)
	findInEligible = func(n syntax.Node) {
		if n.Kind() == syntax.Function && slices.ContainsFunc(n.All(syntax.PartParameters), func(p syntax.Node) bool { return c.given(n, p) }) {
			find(n)
			return
		}
		for _, child := range n.Children() {
			findInEligible(child)
		}
	}
	for _, t := range c.trees {
		if c.loaded(t) {
			find(t.Root())
		} else {
			findInEligible(t.Root())
		}
	}
	return c.places
}

// isMemberSetter reports whether a call sets a member by dynamic name.
func isMemberSetter(p *project, call syntax.Node) bool {
	id := p.Identity(call.One(syntax.PartCallee))
	return id.Outcome == resolve.External && slices.Contains(call.Tree().Surface().Rules.MemberSetters, id.FullName())
}

// putInto lists the values that a statement puts into a place, or that a call gets
// beside it or as a member of it.
func putInto(place syntax.Node) []syntax.Node {
	for n := place; ; n = n.Parent() {
		up := n.Parent()
		if !up.Valid() {
			return nil
		}
		switch up.Kind() {
		case syntax.Binding:
			if slices.Contains(up.All(syntax.PartTargets), n) {
				return up.All(syntax.PartValues)
			}
			return nil
		case syntax.Call:
			if up.One(syntax.PartCallee) == place {
				return nil
			}
			return slices.DeleteFunc(up.All(syntax.PartArguments), func(a syntax.Node) bool { return a == n })
		case syntax.Member, syntax.Index:
			if up.One(syntax.PartObject) != n {
				return nil
			}
		case syntax.Argument:
		default:
			return nil
		}
	}
}

// functionOf returns the function that a place is in.
func functionOf(n syntax.Node) syntax.Node {
	for n = n.Parent(); n.Valid() && n.Kind() != syntax.Function; n = n.Parent() {
	}
	return n
}

// boundTo lists what a function gives a variable of its own, without descending
// into nested functions, lambdas, or classes.
func boundTo(n syntax.Node, name string) []syntax.Node {
	if !n.Valid() {
		return nil
	}
	var out []syntax.Node
	var walk func(syntax.Node)
	walk = func(cur syntax.Node) {
		is := func(target syntax.Node) bool { return holdsName(target, name) }
		switch {
		case cur.Kind() == syntax.Binding && slices.ContainsFunc(cur.All(syntax.PartTargets), is):
			out = append(out, cur.All(syntax.PartValues)...)
		case cur.Kind() == syntax.Loop && is(cur.One(syntax.PartTarget)):
			out = append(out, cur.One(syntax.PartOver))
		}
		for _, child := range cur.Children() {
			if child.Kind() == syntax.Function || child.Kind() == syntax.Lambda || child.Kind() == syntax.Class {
				continue
			}
			walk(child)
		}
	}
	walk(n)
	return out
}

// fromOutside reports whether a function declares that a variable belongs to an
// enclosing/global scope, without descending into nested functions or classes.
func fromOutside(n syntax.Node, name string) bool {
	if !n.Valid() {
		return false
	}
	var walk func(syntax.Node) bool
	walk = func(cur syntax.Node) bool {
		if cur.Kind() == syntax.Binding && cur.Attr(syntax.AttrScope) != "" && slices.ContainsFunc(cur.All(syntax.PartTargets), func(t syntax.Node) bool { return holdsName(t, name) }) {
			return true
		}
		for _, child := range cur.Children() {
			if child.Kind() == syntax.Function || child.Kind() == syntax.Lambda || child.Kind() == syntax.Class {
				continue
			}
			if walk(child) {
				return true
			}
		}
		return false
	}
	return walk(n)
}

// holdsName reports whether a target binds the name, alone or among others.
func holdsName(target syntax.Node, name string) bool {
	if !target.Valid() || target.Kind() == syntax.Member || target.Kind() == syntax.Index {
		return false
	}
	return target.Kind() == syntax.Name && target.Name() == name || slices.ContainsFunc(target.Children(), func(n syntax.Node) bool { return holdsName(n, name) })
}
