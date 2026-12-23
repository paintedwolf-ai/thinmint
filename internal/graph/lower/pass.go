package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type argument struct {
	label  string
	spread bool
	value  *graph.Value
}

// passing gives arguments to parameters, each once.
type passing struct{ rest []argument }

func (p *passing) take(is func(argument) bool) (argument, bool) {
	i := slices.IndexFunc(p.rest, is)
	if i < 0 {
		return argument{}, false
	}
	a := p.rest[i]
	p.rest = slices.Delete(p.rest, i, i+1)
	return a, true
}

// pass binds the parameters of the function that was entered.
func (c call) pass(fn *closure) {
	parameters := c.passSelf(fn)
	spread := slices.ContainsFunc(c.arguments, func(a argument) bool { return a.spread })
	left := passing{slices.Clone(c.arguments)}
	first := func(a argument) bool { return a.label == "" }
	for _, p := range parameters {
		name, variadic := parameterName(p), p.Attr(syntax.AttrVariadic)
		a, ok := left.take(func(a argument) bool { return a.label != "" && a.label == name })
		if !ok && variadic == "" {
			// What a spread gives can take any place after it.
			if i := slices.IndexFunc(left.rest, first); i >= 0 && !left.rest[i].spread {
				a, ok = left.take(first)
			}
		}
		switch {
		case ok:
			c.bind(p, a.value)
		case variadic != "":
			c.bind(p, c.collected(p, &left))
		case p.One(syntax.PartDefault).Valid() && !spread:
			c.bind(p, c.value(p.One(syntax.PartDefault)))
		default:
			c.bind(p, nil)
		}
	}
}

// passSelf binds the current object and returns the other parameters.
func (c call) passSelf(fn *closure) []syntax.Node {
	parameters := fn.node.All(syntax.PartParameters)
	if r := fn.node.One(syntax.PartReceiver); r.Valid() {
		c.bind(r, fn.self)
	} else if fn.self != nil && c.rules.MemberSelf.FirstParameter && len(parameters) > 0 && !fn.node.Has(syntax.IsStatic) {
		c.bind(parameters[0], fn.self)
		return parameters[1:]
	}
	return parameters
}

func parameterName(p syntax.Node) string {
	if l := p.Label(); l != "" {
		return l
	}
	if t := p.One(syntax.PartTarget); t.Valid() {
		return t.Name()
	}
	return ""
}

// collected is what a variadic parameter takes.
func (c call) collected(p syntax.Node, left *passing) *graph.Value {
	var parts []*graph.Value
	labels := p.Attr(syntax.AttrVariadic) == "map"
	for {
		a, ok := left.take(func(a argument) bool { return a.spread || (a.label != "") == labels })
		if !ok {
			return c.derived(p, collectionKind, parts...)
		}
		if a.spread {
			a.value = c.derived(p, spreadKind, a.value)
		}
		parts = append(parts, a.value)
	}
}
