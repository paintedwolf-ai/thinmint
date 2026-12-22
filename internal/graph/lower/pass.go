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
func (w *walker) pass(fn *closure, arguments []argument) {
	parameters := fn.node.All(syntax.PartParameters)
	if r := fn.node.One(syntax.PartReceiver); r.Valid() {
		w.bind(r, fn.self)
	} else if fn.self != nil && w.rules.MemberSelf.FirstParameter && len(parameters) > 0 && !fn.node.Has(syntax.IsStatic) {
		w.bind(parameters[0], fn.self)
		parameters = parameters[1:]
	}
	spread := slices.ContainsFunc(arguments, func(a argument) bool { return a.spread })
	left := passing{slices.Clone(arguments)}
	for _, p := range parameters {
		name, variadic := parameterName(p), p.Attr(syntax.AttrVariadic)
		a, ok := left.take(func(a argument) bool { return a.label != "" && a.label == name })
		if !ok && variadic == "" {
			a, ok = left.take(func(a argument) bool { return a.label == "" && !a.spread })
		}
		switch {
		case ok:
			w.bind(p, a.value)
		case variadic != "":
			w.bind(p, w.collected(p, &left))
		case p.One(syntax.PartDefault).Valid() && !spread:
			w.bind(p, w.eval(p.One(syntax.PartDefault)))
		default:
			w.bind(p, nil)
		}
	}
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
func (w *walker) collected(p syntax.Node, left *passing) *graph.Value {
	var parts []*graph.Value
	labels := p.Attr(syntax.AttrVariadic) == "map"
	for {
		a, ok := left.take(func(a argument) bool { return a.spread || (a.label != "") == labels })
		if !ok {
			return w.derived(p, collectionKind, parts...)
		}
		if a.spread {
			a.value = w.derived(p, spreadKind, a.value)
		}
		parts = append(parts, a.value)
	}
}
