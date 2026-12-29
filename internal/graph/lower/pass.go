package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

type argument struct {
	at         syntax.Node
	spread     bool
	keyed      bool
	keys       []string
	knownKeys  bool
	invalidKey bool
	minLen     int
	knownLen   bool
	value      *graph.Value
}

func (a argument) label() string {
	if !a.at.Valid() { // implicit argument
		return ""
	}
	return a.at.Label()
}

func supplied(n syntax.Node, value *graph.Value) argument {
	kind := n.Attr(syntax.AttrSpread)
	a := argument{at: n, spread: kind != "", keyed: kind == "map", value: value}
	if a.keyed {
		a.keys, a.knownKeys, a.invalidKey = mapSpreadKeys(n.One(syntax.PartValue))
	} else if a.spread {
		a.minLen, a.knownLen = listSpreadLen(n.One(syntax.PartValue))
	}
	return a
}

// mapSpreadKeys extracts deduplicated statically known string keys from a
// literal mapping spread, recursively flattening nested literal map spreads
// within bounded depth and entry work. It distinguishes a complete key set,
// an unknown remainder, and a definite non-string literal key.
func mapSpreadKeys(v syntax.Node) (keys []string, complete, invalid bool) {
	const (
		maxDepth   = 32
		maxEntries = 256
	)
	complete = true
	seen := map[string]struct{}{}
	visited := 0
	var walk func(n syntax.Node, depth int)
	walk = func(n syntax.Node, depth int) {
		if invalid {
			return
		}
		if depth > maxDepth || !n.Valid() || n.Kind() != syntax.Collection || n.Attr(syntax.AttrForm) != "map" {
			complete = false
			return
		}
		for _, e := range n.All(syntax.PartEntries) {
			visited++
			if visited > maxEntries {
				complete = false
				return
			}
			if e.Kind() != syntax.Entry {
				complete = false
				continue
			}
			if e.Attr(syntax.AttrSpread) != "" {
				walk(e.One(syntax.PartValue), depth+1)
				continue
			}
			k := e.One(syntax.PartKey)
			if !k.Valid() {
				complete = false
				continue
			}
			if k.Kind() == syntax.Literal && k.Literal().Complete {
				if k.Literal().Form != "text" {
					invalid = true
					return
				}
				name := k.Literal().Value
				if _, dup := seen[name]; !dup {
					seen[name] = struct{}{}
					keys = append(keys, name)
				}
				continue
			}
			complete = false
		}
	}
	walk(v, 0)
	return keys, complete, invalid
}

// listSpreadLen returns a bounded lower bound on the number of positional
// elements produced by a literal list or tuple spread and whether that count
// is exact (no unknown inner spreads or bound truncation).
func listSpreadLen(v syntax.Node) (minLen int, exact bool) {
	const (
		maxDepth   = 32
		maxEntries = 256
	)
	total, visited := 0, 0
	exact = true
	var walk func(n syntax.Node, depth int)
	walk = func(n syntax.Node, depth int) {
		if depth > maxDepth || !n.Valid() || n.Kind() != syntax.Collection {
			exact = false
			return
		}
		form := n.Attr(syntax.AttrForm)
		if form != "list" && form != "tuple" {
			exact = false
			return
		}
		for _, e := range n.All(syntax.PartEntries) {
			visited++
			if visited > maxEntries {
				exact = false
				return
			}
			if e.Attr(syntax.AttrSpread) != "" {
				walk(e.One(syntax.PartValue), depth+1)
				continue
			}
			total++
		}
	}
	walk(v, 0)
	return total, exact
}

func passedArgs(arguments []argument) []passed {
	given := make([]passed, len(arguments))
	for i, a := range arguments {
		given[i] = passed{label: a.label(), spread: a.spread, keyed: a.keyed, keys: a.keys, knownKeys: a.knownKeys, invalidKey: a.invalidKey, minLen: a.minLen, knownLen: a.knownLen}
	}
	return given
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
	if first.label() == "" {
		c.arguments = c.arguments[1:]
		return first.value
	}
	parameters := fn.All(syntax.PartParameters)
	if len(parameters) == 0 || parameters[0].Attr(syntax.AttrBy) == "position" {
		return nil
	}
	name := parameterName(parameters[0])
	left := passing{slices.Clone(c.arguments)}
	receiver, ok := left.take(func(a argument) bool { return a.label() == name && !a.spread })
	if !ok {
		return nil
	}
	c.arguments = left.rest
	return receiver.value
}

// pass binds parameters, remembering unresolved ones for calls with possible
// spread writes. Strict calls fail only for a definite argument mismatch.
func (c call) pass(fn *closure) bool {
	receiver, parameters := c.passSelf(fn)
	given := passedArgs(c.arguments)
	var changes []changing
	if fn.node != c.at && slices.ContainsFunc(given, func(a passed) bool { return a.spread }) {
		changes = c.summary(fn.node).changes
	}
	var unbound map[syntax.Node]*graph.Value
	bindUnknown := func(p syntax.Node) {
		var v *graph.Value
		if len(changes) != 0 {
			if unbound == nil {
				unbound = make(map[syntax.Node]*graph.Value)
			}
			v = c.made(p, "id")
			v.Unknown = true
			unbound[p] = v
		}
		c.bind(p, v)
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
				c.bind(p, c.collected(p, c.arguments, plan[i].indices))
			case slotDefault:
				v, made := fn.defaults[p]
				if !made {
					v = c.value(p.One(syntax.PartDefault))
				}
				c.bind(p, v)
			default:
				bindUnknown(p)
			}
		}
	} else {
		sel := newArgSelector(given)
		for _, p := range parameters {
			if p.Attr(syntax.AttrVariadic) != "" {
				c.bind(p, c.collected(p, c.arguments, sel.takeVariadic(p)))
			} else if ai := sel.takeSingle(p); ai >= 0 {
				c.bind(p, c.arguments[ai].value)
			} else if p.One(syntax.PartDefault).Valid() && !spreadMaySupply(p.Attr(syntax.AttrBy), given) {
				v, made := fn.defaults[p]
				if !made {
					v = c.value(p.One(syntax.PartDefault))
				}
				c.bind(p, v)
			} else {
				bindUnknown(p)
			}
		}
	}
	if len(changes) != 0 {
		spread{&c.state}.projectArguments(c, fn, changes, given, unbound)
	}
	return true
}

// An unbound parameter selects a possible occupant. A write through it
// must reach the live storage even after a captured alias changes it.
// Project effects without such a binding before any path can leave.
func (w spread) projectArguments(c call, fn *closure, changes []changing, given []passed, unbound map[syntax.Node]*graph.Value) {
	parameters := fn.node.All(syntax.PartParameters)
	bound := fn.self != nil && c.takesSelf(c.rules, fn.node)
	for _, of := range changes {
		if of.of != anArgument {
			continue
		}
		indices, sure := candidateIndices(parameters, of.param, given, bound)
		if sure || len(indices) == 0 {
			continue
		}
		var param *graph.Value
		if of.param > 0 && of.param <= len(parameters) {
			param = unbound[parameters[of.param-1]]
		}
		var by *graph.Value
		if param != nil {
			by = w.someOf[param]
		}
		if by == nil {
			by = w.made(c.at, "call")
			if param != nil {
				w.someOf[param] = by
			}
		}
		for _, i := range indices {
			a := c.arguments[i]
			switch {
			case a.value == nil:
				continue
			case param != nil:
				w.projectArgument(by, a)
			case a.spread || of.inside:
				w.mutation().loseInside(a.value, by)
			default:
				w.mutation().given(a.value, by)
			}
		}
	}
}

func (w spread) projectArgument(source *graph.Value, a argument) {
	if !a.spread {
		w.keepProjection(source, a.value)
		return
	}
	// Follow nested expansions and selections to the supplied elements.
	// Keep the occupants themselves so a later wrapper edit cannot
	// redirect a write through the parameter.
	w.walkHeld([]*graph.Value{a.value}, func(container *graph.Value) []*graph.Value {
		w.cost.Work += 1 + len(container.Args) + len(container.Deps) + len(w.byObject[container]) + len(w.storedBy[container])
		if w.overBudget() {
			return nil
		}
		var next []*graph.Value
		if from := w.someOf[container]; from != nil {
			next = append(next, from)
		}
		for _, v := range w.heldBy(container) {
			switch {
			case v == nil:
				continue
			case container.Kind == graph.JoinKind:
				next = append(next, v)
			case v.Kind == spreadKind:
				next = append(next, v.Args...)
			case v.Kind == pairKind:
				if a.keyed {
					w.keepProjection(source, v.Args[len(v.Args)-1])
				} else if len(v.Args) == 2 {
					w.keepProjection(source, v.Args[0])
				}
			default:
				w.keepProjection(source, v)
			}
		}
		return next
	})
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
		if g.invalidKey {
			return nil, false
		}
		if !g.spread && g.label != "" {
			if seen[g.label] {
				return nil, false
			}
			seen[g.label] = true
		} else if g.spread && g.keyed {
			for _, k := range g.keys {
				if seen[k] {
					return nil, false
				}
				seen[k] = true
			}
		}
	}
	used, plan, hasBound := make([]bool, len(given)), make([]paramSlot, len(parameters)), make([]bool, len(parameters))
	usedKeys := map[string]bool{}
	hasAnyListSpread := slices.ContainsFunc(given, func(g passed) bool { return g.spread && !g.keyed })
	hasUnknownList := slices.ContainsFunc(given, func(g passed) bool { return g.spread && !g.keyed && !g.knownLen })
	hasUnknownMap := slices.ContainsFunc(given, func(g passed) bool { return g.spread && g.keyed && !g.knownKeys })
	posEnd := 0
	for posEnd < len(parameters) && parameters[posEnd].Attr(syntax.AttrVariadic) == "" && parameters[posEnd].Attr(syntax.AttrBy) != "name" {
		posEnd++
	}
	hasStarArgs := slices.ContainsFunc(parameters, func(p syntax.Node) bool { return p.Attr(syntax.AttrVariadic) == "list" })
	prefixBound := 0
	for i, ai := 0, 0; i < posEnd; i++ {
		for ai < len(given) {
			g := given[ai]
			if g.label != "" || (g.spread && g.keyed) {
				ai++
				continue
			}
			if g.spread && g.knownLen && g.minLen == 0 {
				used[ai] = true
				ai++
				continue
			}
			break
		}
		if ai >= len(given) || given[ai].spread {
			break
		}
		used[ai], plan[i], hasBound[i] = true, paramSlot{kind: slotArg, arg: ai}, true
		prefixBound = i + 1
		ai++
	}
	for i, p := range parameters {
		name := parameterName(p)
		if p.Attr(syntax.AttrVariadic) != "" || p.Attr(syntax.AttrBy) == "position" || name == "" {
			continue
		}
		for ai, g := range given {
			if !used[ai] && !g.spread && g.label == name {
				if hasBound[i] {
					return nil, false
				}
				used[ai], plan[i], hasBound[i] = true, paramSlot{kind: slotArg, arg: ai}, true
				break
			}
			if g.spread && g.keyed && slices.Contains(g.keys, name) {
				if hasBound[i] {
					return nil, false
				}
				usedKeys[name], hasBound[i] = true, true
				break
			}
		}
	}
	var acceptList, acceptMap bool
	posLimit := prefixBound
	for posLimit < posEnd && !hasBound[posLimit] {
		posLimit++
	}
	if hasAnyListSpread {
		var posItems []int
		spreadMin, posNonSpread := 0, 0
		for ai, g := range given {
			if used[ai] {
				continue
			}
			if g.spread && !g.keyed {
				if g.knownLen && g.minLen == 0 {
					used[ai] = true
					continue
				}
				posItems = append(posItems, ai)
				spreadMin += g.minLen
			} else if !g.spread && g.label == "" {
				posItems = append(posItems, ai)
				posNonSpread++
				if !hasStarArgs {
					used[ai] = true
				}
			}
		}
		availPos := posLimit - prefixBound
		if (!hasStarArgs || posLimit < posEnd) && spreadMin+posNonSpread > availPos {
			return nil, false
		}
		// Bind positional arguments whose exact slot is proven from the left
		// (only passing over known-length literal spreads) and mark slots
		// covered by exact-length spreads.
		leftSlot := prefixBound
		leftStop := len(posItems)
		for idx, ai := range posItems {
			g := given[ai]
			if g.spread {
				if !g.knownLen {
					leftStop = idx
					break
				}
				end := min(posLimit, leftSlot+g.minLen)
				for s := leftSlot; s < end; s++ {
					hasBound[s] = true
					acceptList = true
				}
				leftSlot += g.minLen
				continue
			}
			if leftSlot < posLimit {
				plan[leftSlot], hasBound[leftSlot] = paramSlot{kind: slotArg, arg: ai}, true
				used[ai] = true
			}
			leftSlot++
		}
		// Bind positional arguments after the last unknown-length spread from
		// the right only when every remaining open slot must be filled positionally.
		if !hasStarArgs && leftStop < len(posItems) {
			exact := true
			for i := leftSlot; i < posLimit; i++ {
				if parameters[i].One(syntax.PartDefault).Valid() || (parameters[i].Attr(syntax.AttrBy) != "position" && hasUnknownMap) {
					exact = false
					break
				}
			}
			if exact {
				rightSlot := posLimit
				for idx := len(posItems) - 1; idx > leftStop; idx-- {
					ai := posItems[idx]
					g := given[ai]
					if g.spread {
						if !g.knownLen {
							break
						}
						for s := max(leftSlot, rightSlot-g.minLen); s < rightSlot; s++ {
							hasBound[s] = true
							acceptList = true
						}
						rightSlot -= g.minLen
						continue
					}
					rightSlot--
					plan[rightSlot], hasBound[rightSlot] = paramSlot{kind: slotArg, arg: ai}, true
				}
			}
		}
	}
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
			canList := by != "name" && i < posLimit && hasUnknownList
			canMap := by != "position" && hasUnknownMap
			if canList || canMap {
				acceptList, acceptMap, hasBound[i] = acceptList || canList, acceptMap || canMap, true
			} else if !p.One(syntax.PartDefault).Valid() {
				return nil, false
			} else {
				plan[i], hasBound[i] = paramSlot{kind: slotDefault}, true
			}
		}
	}
	for ai, g := range given {
		if used[ai] {
			continue
		}
		if !g.spread {
			return nil, false
		}
		if !g.keyed {
			if !acceptList {
				return nil, false
			}
			continue
		}
		for _, k := range g.keys {
			if !usedKeys[k] {
				return nil, false
			}
		}
		if !g.knownKeys && !acceptMap {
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
	label      string
	spread     bool
	keyed      bool
	keys       []string
	knownKeys  bool
	invalidKey bool
	minLen     int
	knownLen   bool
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

// argumentCandidates returns the call-argument indices that may supply param
// (1-based over fn's parameters) and whether the binding is a single definite
// non-spread argument.
func argumentCandidates(fn syntax.Node, param int, given []passed, boundMethod bool) ([]int, bool) {
	if !fn.Valid() {
		return candidateIndices(nil, 0, given, boundMethod)
	}
	return candidateIndices(fn.All(syntax.PartParameters), param, given, boundMethod)
}

func candidateIndices(parameters []syntax.Node, param int, given []passed, boundMethod bool) (indices []int, sure bool) {
	allIndices := func() []int {
		out := make([]int, len(given))
		for i := range given {
			out[i] = i
		}
		return out
	}
	if param == 0 {
		return allIndices(), false
	}
	if boundMethod {
		if param <= 1 || param > len(parameters) {
			return allIndices(), false
		}
		parameters = parameters[1:]
		param--
	}
	if param > len(parameters) {
		return nil, false
	}
	sel := newArgSelector(given)
	for i, p := range parameters[:param] {
		if p.Attr(syntax.AttrVariadic) != "" {
			idx := sel.takeVariadic(p)
			if i == param-1 {
				return idx, false
			}
			continue
		}
		ai := sel.takeSingle(p)
		if i < param-1 {
			continue
		}
		if ai >= 0 {
			return []int{ai}, true
		}
		by, name := p.Attr(syntax.AttrBy), parameterName(p)
		var out []int
		sawPosSpread := false
		for gi, g := range given {
			if g.spread && !g.keyed {
				sawPosSpread = true
			}
			if sel.used[gi] {
				continue
			}
			if !g.spread {
				if by != "name" && g.label == "" && sawPosSpread {
					out = append(out, gi)
				}
				continue
			}
			if g.keyed {
				if by == "position" || (g.knownKeys && name != "" && !slices.Contains(g.keys, name)) {
					continue
				}
			} else if by == "name" {
				continue
			}
			out = append(out, gi)
		}
		return out, false
	}
	return nil, false
}

// taken says which argument a parameter takes, or -1 if the call
// leaves it out. It is not known where a spread stands or a parameter takes
// several, nor for a method, which can be called with its object as an argument.
func taken(fn syntax.Node, param int, given []passed, method bool) (argument int, known bool) {
	if !fn.Valid() || param == 0 || method || slices.ContainsFunc(given, func(g passed) bool { return g.spread }) {
		return 0, false
	}
	indices, sure := argumentCandidates(fn, param, given, false)
	if !sure {
		if len(indices) == 0 && param <= len(fn.All(syntax.PartParameters)) && fn.All(syntax.PartParameters)[param-1].Attr(syntax.AttrVariadic) == "" {
			return -1, true
		}
		return 0, false
	}
	return indices[0], true
}

func parameterName(p syntax.Node) string {
	if t := p.One(syntax.PartTarget); t.Valid() {
		return t.Name()
	}
	return ""
}

// collected is what a variadic parameter takes.
func (m *maker) collected(p syntax.Node, args []argument, indices []int) *graph.Value {
	keyed := p.Attr(syntax.AttrVariadic) == "map"
	parts := make([]*graph.Value, 0, len(indices))
	for _, i := range indices {
		a := args[i]
		v := a.value
		if a.spread {
			v = m.derived(p, spreadKind, v)
		} else if keyed {
			key := m.literal(a.at, syntax.LiteralValue{Form: "text", Value: a.label(), Complete: true})
			v = m.pair(a.at, key, v)
		}
		parts = append(parts, v)
	}
	v := m.derived(p, collectionKind, parts...)
	if keyed {
		v.Name = "map"
	}
	m.about[v] = about{storage: collectionStorage}
	return v
}
