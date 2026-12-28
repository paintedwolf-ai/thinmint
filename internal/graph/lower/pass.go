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
	if len(parameters) == 0 || parameters[0].Attr(syntax.AttrBy) == "position" {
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

// pass binds the parameters of the function that was entered. It returns false
// only when a strict Python call is definitely invalid or ambiguous under
// Python's call-binding rules.
func (c call) pass(fn *closure) bool {
	receiver, parameters := c.passSelf(fn)
	given := make([]passed, len(c.arguments))
	for i, a := range c.arguments {
		given[i] = passed{label: a.label, spread: a.spread, keyed: a.keyed}
	}
	if c.rules.CallStrictArguments && fn.node != c.at {
		plan, ok := planStrictArguments(receiver, parameters, given)
		if !ok {
			return false
		}
		for i, p := range parameters {
			switch plan[i].kind {
			case slotArg:
				c.bind(p, c.arguments[plan[i].arg].value)
			case slotVariadic:
				c.bind(p, c.collected(p, plan[i].indices))
			case slotDefault:
				v, made := fn.defaults[p]
				if !made {
					v = c.value(p.One(syntax.PartDefault))
				}
				c.bind(p, v)
			default:
				c.bind(p, nil)
			}
		}
		return true
	}
	sel := newArgSelector(given)
	for _, p := range parameters {
		if p.Attr(syntax.AttrVariadic) != "" {
			c.bind(p, c.collected(p, sel.takeVariadic(p)))
		} else if ai := sel.takeSingle(p); ai >= 0 {
			c.bind(p, c.arguments[ai].value)
		} else if p.One(syntax.PartDefault).Valid() && !spreadMaySupply(p.Attr(syntax.AttrBy), given) {
			v, made := fn.defaults[p]
			if !made {
				v = c.value(p.One(syntax.PartDefault))
			}
			c.bind(p, v)
		} else {
			c.bind(p, nil)
		}
	}
	return true
}

type slotKind uint8

const (
	slotUnknown slotKind = iota
	slotArg
	slotVariadic
	slotDefault
)

type paramSlot struct {
	kind    slotKind
	arg     int
	indices []int
}

// planStrictArguments resolves strict Python call-argument selection purely
// over parameter and argument metadata, independent of graph lowering.
func planStrictArguments(receiver syntax.Node, parameters []syntax.Node, given []passed) ([]paramSlot, bool) {
	seen := map[string]bool{}
	if receiver.Valid() && receiver.Attr(syntax.AttrBy) != "position" {
		if name := parameterName(receiver); name != "" {
			seen[name] = true
		}
	}
	for _, g := range given {
		if !g.spread && g.label != "" {
			if seen[g.label] {
				return nil, false
			}
			seen[g.label] = true
		}
	}
	used, plan, hasBound := make([]bool, len(given)), make([]paramSlot, len(parameters)), make([]bool, len(parameters))
	hasList := slices.ContainsFunc(given, func(g passed) bool { return g.spread && !g.keyed })
	hasMap := slices.ContainsFunc(given, func(g passed) bool { return g.spread && g.keyed })
	for i, ai := 0, 0; i < len(parameters); i++ {
		if parameters[i].Attr(syntax.AttrVariadic) != "" || parameters[i].Attr(syntax.AttrBy) == "name" {
			break
		}
		for ai < len(given) && (given[ai].label != "" || (given[ai].spread && given[ai].keyed)) {
			ai++
		}
		if ai >= len(given) || given[ai].spread {
			break
		}
		used[ai], plan[i], hasBound[i] = true, paramSlot{kind: slotArg, arg: ai}, true
		ai++
	}
	for i, p := range parameters {
		name := parameterName(p)
		if p.Attr(syntax.AttrVariadic) != "" || p.Attr(syntax.AttrBy) == "position" || name == "" {
			continue
		}
		for ai, g := range given {
			if used[ai] || g.spread || g.label != name {
				continue
			}
			if hasBound[i] {
				return nil, false
			}
			used[ai], plan[i], hasBound[i] = true, paramSlot{kind: slotArg, arg: ai}, true
			break
		}
	}
	var acceptList, acceptMap bool
	for i, p := range parameters {
		if v := p.Attr(syntax.AttrVariadic); v != "" {
			labels := v == "map"
			var idx []int
			for ai, g := range given {
				if !used[ai] && ((g.spread && g.keyed == labels) || (!g.spread && (g.label != "") == labels)) {
					used[ai] = true
					idx = append(idx, ai)
				}
			}
			plan[i], hasBound[i] = paramSlot{kind: slotVariadic, indices: idx}, true
		} else if !hasBound[i] {
			by := p.Attr(syntax.AttrBy)
			if (by != "name" && hasList) || (by != "position" && hasMap) {
				acceptList, acceptMap, hasBound[i] = acceptList || by != "name", acceptMap || by != "position", true
			} else if !p.One(syntax.PartDefault).Valid() {
				return nil, false
			} else {
				plan[i], hasBound[i] = paramSlot{kind: slotDefault}, true
			}
		}
	}
	for ai, g := range given {
		if !used[ai] && !(g.spread && ((g.keyed && acceptMap) || (!g.keyed && acceptList))) {
			return nil, false
		}
	}
	return plan, true
}

// passSelf binds the current object and returns the receiver and other parameters.
func (c call) passSelf(fn *closure) (syntax.Node, []syntax.Node) {
	receiver, parameters := c.methodParameters(c.rules, fn.node, fn.self != nil)
	if receiver.Valid() {
		c.bind(receiver, fn.self)
	}
	return receiver, parameters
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
	keyed  bool
}

// argSelector assigns call arguments to parameters, each once, respecting
// parameter passing modes (positional-only, keyword-only) and variadics.
type argSelector struct {
	given []passed
	used  []bool
}

func newArgSelector(given []passed) argSelector {
	return argSelector{given: given, used: make([]bool, len(given))}
}

func (s *argSelector) firstUnused(match func(passed) bool) int {
	for i, g := range s.given {
		if !s.used[i] && match(g) {
			return i
		}
	}
	return -1
}

func (s *argSelector) takeSingle(p syntax.Node) int {
	name, by, variadic := parameterName(p), p.Attr(syntax.AttrBy), p.Attr(syntax.AttrVariadic)
	if variadic != "" {
		return -1
	}
	if by != "position" && name != "" {
		if ai := s.firstUnused(func(g passed) bool {
			return !g.spread && g.label != "" && g.label == name
		}); ai >= 0 {
			s.used[ai] = true
			return ai
		}
	}
	if by != "name" {
		// What a spread gives can take any place after it.
		if ai := s.firstUnused(func(g passed) bool {
			return g.label == ""
		}); ai >= 0 && !s.given[ai].spread {
			s.used[ai] = true
			return ai
		}
	}
	return -1
}

func (s *argSelector) takeVariadic(p syntax.Node) []int {
	labels := p.Attr(syntax.AttrVariadic) == "map"
	var out []int
	for ai, g := range s.given {
		if s.used[ai] {
			continue
		}
		if (g.spread && g.keyed == labels) || (!g.spread && (g.label != "") == labels) {
			s.used[ai] = true
			out = append(out, ai)
		}
	}
	return out
}

func spreadMaySupply(by string, given []passed) bool {
	return slices.ContainsFunc(given, func(g passed) bool {
		if !g.spread {
			return false
		}
		switch by {
		case "position":
			return !g.keyed
		case "name":
			return g.keyed
		default:
			return true
		}
	})
}

// taken says which argument a parameter takes, or -1 if the call
// leaves it out. It is not known where a spread stands or a parameter takes
// several, nor for a method, which can be called with its object as an argument.
func taken(fn syntax.Node, param int, given []passed, method bool) (argument int, known bool) {
	if !fn.Valid() || param == 0 || method || slices.ContainsFunc(given, func(g passed) bool { return g.spread }) {
		return 0, false
	}
	parameters := fn.All(syntax.PartParameters)
	if param > len(parameters) {
		return 0, false
	}
	sel := newArgSelector(given)
	for i, p := range parameters[:param] {
		if p.Attr(syntax.AttrVariadic) != "" {
			if i == param-1 {
				return 0, false
			}
			sel.takeVariadic(p)
			continue
		}
		ai := sel.takeSingle(p)
		if i == param-1 {
			return ai, true
		}
	}
	return 0, false
}

func parameterName(p syntax.Node) string {
	if t := p.One(syntax.PartTarget); t.Valid() {
		return t.Name()
	}
	return ""
}

// collected is what a variadic parameter takes.
func (c call) collected(p syntax.Node, indices []int) *graph.Value {
	parts := make([]*graph.Value, 0, len(indices))
	for _, i := range indices {
		a := c.arguments[i]
		v := a.value
		if a.spread {
			v = c.derived(p, spreadKind, v)
		}
		parts = append(parts, v)
	}
	v := c.derived(p, collectionKind, parts...)
	c.about[v] = about{storage: collectionStorage}
	return v
}
