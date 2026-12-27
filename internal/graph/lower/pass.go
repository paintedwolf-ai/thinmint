package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

type argument struct {
	label  string
	spread bool
	keyed  bool
	value  *graph.Value
}

func supplied(n syntax.Node, value *graph.Value) argument {
	kind := n.Attr(syntax.AttrSpread)
	return argument{label: n.Label(), spread: kind != "", keyed: kind == "map", value: value}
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

// takeReceiver removes the object passed explicitly to a method selected
// on a type. It may be named after the method's first parameter.
func (c *call) takeReceiver(fn syntax.Node) *graph.Value {
	if len(c.arguments) == 0 || c.arguments[0].spread {
		return nil
	}
	first := c.arguments[0]
	if first.label == "" {
		c.arguments = c.arguments[1:]
		return first.value
	}
	parameters := fn.All(syntax.PartParameters)
	if len(parameters) == 0 {
		return nil
	}
	name := parameterName(parameters[0])
	left := passing{slices.Clone(c.arguments)}
	receiver, ok := left.take(func(a argument) bool { return a.label == name && !a.spread })
	if !ok {
		return nil
	}
	c.arguments = left.rest
	return receiver.value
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
			v, made := fn.defaults[p]
			if !made {
				v = c.value(p.One(syntax.PartDefault))
			}
			c.bind(p, v)
		default:
			c.bind(p, nil)
		}
	}
}

// passSelf binds the current object and returns the other parameters.
func (c call) passSelf(fn *closure) []syntax.Node {
	receiver, parameters := c.methodParameters(c.rules, fn.node, fn.self != nil)
	if receiver.Valid() {
		c.bind(receiver, fn.self)
	}
	return parameters
}

func (l *Lowerer) methodParameters(rules *language.Rules, fn syntax.Node, bound bool) (syntax.Node, []syntax.Node) {
	parameters := fn.All(syntax.PartParameters)
	receiver := fn.One(syntax.PartReceiver)
	if !receiver.Valid() && bound && l.takesSelf(rules, fn) {
		return parameters[0], parameters[1:]
	}
	return receiver, parameters
}

// takesSelf says that the first parameter of a method is its object.
func (l *Lowerer) takesSelf(rules *language.Rules, fn syntax.Node) bool {
	return rules.MemberSelf.FirstParameter && len(fn.All(syntax.PartParameters)) > 0 && !fn.One(syntax.PartReceiver).Valid() &&
		fn.Parent().Valid() && fn.Parent().Kind() == syntax.Class && !fn.Has(syntax.IsStatic) &&
		!slices.ContainsFunc(fn.All(syntax.PartAnnotations), func(a syntax.Node) bool {
			return resolve.StaticAnnotation(rules, l.Identity, a)
		})
}

// namesBase says that a call runs no method, and gives the object as one of the
// class above: super() in Python.
func namesBase(rules *language.Rules, n syntax.Node) bool {
	callee := n.One(syntax.PartCallee)
	return rules.MemberSelf.FirstParameter && callee.Valid() && callee.Kind() == syntax.Name && slices.Contains(rules.MemberSelf.Base, callee.Name())
}

// passed is how a call writes an argument.
type passed struct {
	label  string
	spread bool
}

// taken says which argument a parameter takes, or -1 if the call
// leaves it out. It is not known where a spread stands or a parameter takes
// several, nor for a method, which can be called with its object as an argument.
func taken(fn syntax.Node, param int, given []passed, method bool) (argument int, known bool) {
	if !fn.Valid() || param == 0 || method || slices.ContainsFunc(given, func(g passed) bool { return g.spread }) {
		return 0, false
	}
	parameters := fn.All(syntax.PartParameters)[:param]
	if slices.ContainsFunc(parameters, func(p syntax.Node) bool { return p.Attr(syntax.AttrVariadic) != "" }) {
		return 0, false
	}
	name := parameterName(parameters[param-1])
	if i := slices.IndexFunc(given, func(g passed) bool { return g.label != "" && g.label == name }); i >= 0 {
		return i, true
	}
	if param <= len(given) && !slices.ContainsFunc(given[:param], func(g passed) bool { return g.label != "" }) {
		return param - 1, true
	}
	if slices.ContainsFunc(given, func(g passed) bool { return g.label != "" }) {
		return 0, false
	}
	return -1, true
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
			v := c.derived(p, collectionKind, parts...)
			c.about[v] = about{storage: collectionStorage}
			return v
		}
		if a.spread {
			a.value = c.derived(p, spreadKind, a.value)
		}
		parts = append(parts, a.value)
	}
}
