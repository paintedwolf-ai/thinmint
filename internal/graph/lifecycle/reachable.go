package lifecycle

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// farthest is how many functions the search for a caller goes through before it
// takes one to exist.
const farthest = 200

// carriers finds which objects in the code can be a test as the runner sees it.
// Its members have common names, so the name of a member says nothing.
type carriers struct {
	*project
	by     *frameworks.MarkReaders
	trees  []*syntax.Tree
	values []string // the names under which the runner supplies one
	loads  map[*syntax.Tree]bool
	uses   map[string][]syntax.Node
	places *places
}

func newCarriers(p *project, by *frameworks.MarkReaders, surface string, trees []*syntax.Tree) *carriers {
	c := &carriers{project: p, by: by, trees: trees, loads: map[*syntax.Tree]bool{}, uses: map[string][]syntax.Node{}}
	for _, m := range p.Registrations(surface) {
		if row, _ := m.Lifecycle(frameworks.Call{}); row != nil && slices.Contains(by.Objects, row.Provides) {
			c.values = append(c.values, m.From[0].Name)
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
		is = id.Outcome == resolve.External && c.object(id)
		return is, is
	}
	_, outside, _ := c.Lineage(id.Decl)
	is = slices.ContainsFunc(outside, func(b resolve.Base) bool { return c.object(b.Identity) })
	return is, is || len(outside) == 0
}

func (c *carriers) object(id resolve.Identity) bool {
	return slices.ContainsFunc(c.by.Objects, func(name string) bool { return is(id, name) })
}

// reached reports whether the runner calls the code around a place, or code
// that does and has a test hands one to it.
func (c *carriers) reached(n syntax.Node, seen map[any]bool) bool {
	if c.loaded(n.Tree()) {
		return true
	}
	for ; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Function && slices.ContainsFunc(n.All(syntax.PartParameters), c.given) {
			return true
		}
		if (n.Kind() == syntax.Function || n.Kind() == syntax.Class) && c.handed(n, seen) {
			return true
		}
	}
	return false
}

// given reports whether a parameter has a test by its type or its name.
func (c *carriers) given(p syntax.Node) bool {
	if slices.Contains(c.values, parameterName(p)) {
		return true
	}
	target := p.One(syntax.PartTarget)
	if !target.Valid() {
		return false
	}
	is, _ := c.typed(target)
	return is
}

// loaded reports whether the runner loads a file by its name, or finds one of
// its hooks in it.
func (c *carriers) loaded(t *syntax.Tree) bool {
	out, ok := c.loads[t]
	if !ok {
		out = slices.Contains(c.by.Files, path.Base(t.Path())) || c.by.Hooks != "" && c.hooks(t.Root())
		c.loads[t] = out
	}
	return out
}

func (c *carriers) hooks(n syntax.Node) bool {
	return n.Kind() == syntax.Function && strings.HasPrefix(n.Name(), c.by.Hooks) || slices.ContainsFunc(n.Children(), c.hooks)
}

// handed reports whether some code hands a test to a function or class. Its
// name decides, since what an object of unknown type calls is unknown too.
func (c *carriers) handed(declaration syntax.Node, seen map[any]bool) bool {
	if seen[declaration] || declaration.Name() == "" {
		return false
	}
	seen[declaration] = true
	if len(seen) > farthest {
		return true
	}
	return slices.ContainsFunc(c.named(declaration.Name()), func(use syntax.Node) bool {
		if up := use.Parent(); up.Kind() == syntax.Call && up.One(syntax.PartCallee) == use {
			return slices.ContainsFunc(up.All(syntax.PartArguments), func(a syntax.Node) bool { return c.hands(argumentValue(a), seen) })
		}
		return c.reached(use, seen) // who gets the function calls it
	})
}

// named lists where the code uses a name. An import does not.
func (c *carriers) named(name string) []syntax.Node {
	out, ok := c.uses[name]
	if ok {
		return out
	}
	var find func(syntax.Node)
	find = func(n syntax.Node) {
		if n.Kind() == syntax.Import {
			return
		}
		if n.Kind() == syntax.Name && n.Name() == name {
			use := n
			if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
				use = up
			}
			out = append(out, use)
		}
		for _, child := range n.Children() {
			find(child)
		}
	}
	for _, t := range c.trees {
		if strings.Contains(t.Source(t.Root().Span()), name) {
			find(t.Root())
		}
	}
	c.uses[name] = out
	return out
}

// kept reports whether an object comes from a place where some code keeps a test:
// a member, a variable outside the function, or something that one of them holds.
// The name of the place decides, as for a function.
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
		return true
	}
	return slices.Contains(c.setBy().names, name) || slices.ContainsFunc(c.named(name), func(use syntax.Node) bool {
		if fn := functionOf(use); use.Kind() == syntax.Name && fn.Valid() && parameterNamed(fn.All(syntax.PartParameters), name).Valid() {
			return false
		}
		return slices.ContainsFunc(putInto(use), func(v syntax.Node) bool { return c.hands(argumentValue(v), seen) })
	})
}

// places are the members that the runner's code gives something that can be a test
// by a function that is told the name.
type places struct {
	names []string
	any   bool // a name that is not constant can be any member
}

func (c *carriers) setBy() *places {
	if c.places != nil {
		return c.places
	}
	c.places = &places{}
	var find func(syntax.Node)
	find = func(n syntax.Node) {
		if n.Kind() == syntax.Call && c.sets(n) {
			args := n.All(syntax.PartArguments)
			if len(args) != 3 {
				c.places.any = true
			} else if c.hands(argumentValue(args[2]), map[any]bool{}) {
				name, constant := c.text(argumentValue(args[1]))
				c.places.names, c.places.any = append(c.places.names, name), c.places.any || !constant
			}
		}
		for _, child := range n.Children() {
			find(child)
		}
	}
	for _, t := range c.trees {
		if c.loaded(t) {
			find(t.Root())
		}
	}
	return c.places
}

// sets reports whether a call sets the member that it is told the name of.
func (c *carriers) sets(call syntax.Node) bool {
	id := c.Identity(call.One(syntax.PartCallee))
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

// boundTo lists what a function gives a variable of its own.
func boundTo(n syntax.Node, name string) []syntax.Node {
	if !n.Valid() {
		return nil
	}
	var out []syntax.Node
	is := func(target syntax.Node) bool { return holdsName(target, name) }
	switch {
	case n.Kind() == syntax.Binding && slices.ContainsFunc(n.All(syntax.PartTargets), is):
		out = append(out, n.All(syntax.PartValues)...)
	case n.Kind() == syntax.Loop && is(n.One(syntax.PartTarget)):
		out = append(out, n.One(syntax.PartOver))
	}
	for _, child := range n.Children() {
		out = append(out, boundTo(child, name)...)
	}
	return out
}

// fromOutside reports whether a function says that a variable is not its own.
func fromOutside(n syntax.Node, name string) bool {
	return n.Kind() == syntax.Binding && n.Attr(syntax.AttrScope) != "" && slices.ContainsFunc(n.All(syntax.PartTargets), func(t syntax.Node) bool { return holdsName(t, name) }) ||
		slices.ContainsFunc(n.Children(), func(child syntax.Node) bool { return fromOutside(child, name) })
}

// holdsName reports whether a target binds the name, alone or among others.
func holdsName(target syntax.Node, name string) bool {
	if !target.Valid() || target.Kind() == syntax.Member || target.Kind() == syntax.Index {
		return false
	}
	return target.Kind() == syntax.Name && target.Name() == name || slices.ContainsFunc(target.Children(), func(n syntax.Node) bool { return holdsName(n, name) })
}
