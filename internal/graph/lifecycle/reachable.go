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
	by     *frameworks.Marks
	trees  []*syntax.Tree
	values []string // the names under which the runner supplies one
	loads  map[*syntax.Tree]bool
	uses   map[string][]syntax.Node
}

func newCarriers(p *project, by *frameworks.Marks, surface string, trees []*syntax.Tree) *carriers {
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
	return c.reached(n, map[syntax.Node]bool{})
}

// hands reports whether an argument can be a test or hold one.
func (c *carriers) hands(n syntax.Node, seen map[syntax.Node]bool) bool {
	if _, constant := c.text(n); constant {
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
func (c *carriers) reached(n syntax.Node, seen map[syntax.Node]bool) bool {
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
func (c *carriers) handed(declaration syntax.Node, seen map[syntax.Node]bool) bool {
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
