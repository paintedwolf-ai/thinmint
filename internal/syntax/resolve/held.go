package resolve

import (
	"maps"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type receiptKey struct{ at, use syntax.Node }

type useRoute struct {
	loop  syntax.Node
	mixed bool
}

type seenKey struct {
	at, loop syntax.Node
	mixed    bool
}

// holding follows a list or record through every name that comes to stand for
// it or for a part of it.
type holding struct {
	*query
	calls  map[syntax.Node][]syntax.Node // receiving arguments and calls on the value
	routes map[receiptKey]syntax.Node    // unique loop node for every path to a call
	seen   map[Binding]map[seenKey]bool
}

// receipt tracks where a value was passed and whether anything else can change it.
type receipt struct {
	calls  map[syntax.Node][]syntax.Node
	routes map[receiptKey]syntax.Node
	ok     bool
}

// receives attaches the uses of a value and its nested items. It is
// false if something else may change a part of it.
// A surrounding argument or call counts only if it can have run before.
func (q evaluation) receives(at syntax.Node, b Binding, d *decl, c Constant) (Constant, bool) {
	got := remember(q.asker, &q.uses, heldIn{b, d.node()}, func() receipt {
		return q.held(b, d, c)
	})
	if !got.ok {
		return Constant{}, false
	}
	h := holding{query: q.query, calls: got.calls, routes: got.routes}
	if !again(at, d.from) {
		h.calls = map[syntax.Node][]syntax.Node{}
		for of, uses := range got.calls {
			for _, use := range uses {
				if !within(at, use) {
					h.calls[of] = append(h.calls[of], use)
				}
			}
		}
	}
	return h.shared(c), true
}

func (q evaluation) held(b Binding, d *decl, c Constant) receipt {
	h := holding{q.query, map[syntax.Node][]syntax.Node{}, map[receiptKey]syntax.Node{}, map[Binding]map[seenKey]bool{}}
	held := []Constant{c}
	// An assignment can be a value itself, as in a = b = [] and f(b := []).
	ok := h.name(b, d.node(), held, useRoute{}) && (d.from.Kind() != syntax.Binding || h.use(d.from, held, useRoute{}))
	return receipt{h.calls, h.routes, ok}
}

// HoldsCall reports whether a binding still holds the result of one call.
// A direct call needs the original binding. A member lookup also needs
// the wrapper not to have been changed through another reference.
func (p *Program) HoldsCall(id Identity, value syntax.Node, member bool) (bool, []Assumption) {
	q := evaluation{p.query()}
	if id.Outcome != Definite || !id.Decl.Valid() || len(id.Writes) != 0 {
		return false, nil
	}
	b := q.declaredBinding(id)
	type callee struct {
		heldIn
		member bool
	}
	ok := remember(q.asker, &q.uses, callee{heldIn{b, value}, member}, func() bool {
		ds := q.declarations(b)
		if len(ds) != 1 || ds[0].value() != value || !ds[0].fixed(q.fileOf(ds[0].node())) || q.addressed(ds[0]) {
			return false
		}
		if !member {
			return true
		}
		got := q.held(b, ds[0], Constant{At: value, opaque: true})
		return got.ok && !slices.ContainsFunc(got.calls[value], func(use syntax.Node) bool {
			return use.Kind() == syntax.Argument
		})
	})
	return ok, q.relied.Items()
}

// Kept lists calls that receive a field or a module constant, or what it holds.
// It is false if other code may change that, or if it is no value of which the
// source shows all.
func (p *Program) Kept(field syntax.Node) (calls []syntax.Node, kept bool, assumed []Assumption) {
	q := evaluation{p.query()}
	f, value := q.fileOf(field), field.One(syntax.PartValue)
	if f != nil && field.Kind() == syntax.Name {
		d := f.saidAt(field)
		if d == nil || d.kind != constant || d.home != f.root || !d.value().Valid() {
			return nil, false, nil
		}
		b := d.binding(f.rules)
		// A shown value need not be a constant. Keep the two proofs separate.
		type shownAt syntax.Node
		got := remember(q.asker, &q.uses, shownAt(field), func() receipt {
			c, ok := q.shown(d.value())
			if !ok {
				return receipt{}
			}
			return q.keptCalls(b, d, c)
		})
		return got.calls[d.value()], got.ok, q.relied.Items()
	}
	if f == nil || !value.Valid() {
		return nil, false, nil
	}
	c, ok := q.shown(value)
	if d := f.declares(field); ok && d != nil {
		if !changes(c) {
			return nil, true, q.relied.Items()
		}
		seen := q.keptCalls(d.binding(f.rules), d, c)
		kept = seen.ok
		for _, got := range seen.calls {
			calls = append(calls, got...)
		}
	}
	return calls, kept, q.relied.Items()
}

// Kept needs whole calls. Collapse their arguments before caching the receipt.
func (q evaluation) keptCalls(b Binding, d *decl, c Constant) receipt {
	got := q.held(b, d, c)
	for at, uses := range got.calls {
		for i, use := range uses {
			if use.Kind() == syntax.Argument {
				uses[i] = use.Parent()
			}
		}
		got.calls[at] = slices.Compact(uses)
	}
	return got
}

// shown is a literal, a function, a type, or a list of such values.
func (q evaluation) shown(n syntax.Node) (Constant, bool) {
	c := Constant{At: n}
	switch n.Kind() {
	case syntax.Literal, syntax.Lambda, syntax.Function:
		return c, true
	case syntax.Name, syntax.Member:
		id := q.identity(n)
		return c, id.Outcome == External || id.Outcome == Definite && (id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Class)
	case syntax.Collection:
	default:
		return c, false
	}
	c.Items = []Constant{}
	for _, e := range n.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
			return c, false
		}
		if key := e.One(syntax.PartKey); key.Valid() {
			if key.Kind() != syntax.Literal {
				return c, false
			}
			l := key.Literal().AsKey(n.Tree().Surface().Rules.MemberKeys)
			if !l.Complete {
				return c, false
			}
			c.Keys = append(c.Keys, Constant{At: key, Literal: l})
		}
		item, ok := q.shown(e.One(syntax.PartValue))
		if !ok {
			return c, false
		}
		c.Items = append(c.Items, item)
	}
	return c, len(c.Keys) == 0 || len(c.Keys) == len(c.Items)
}

// again reports whether a place can run more often than a declaration. One in
// the same run of a function cannot, since each run declares it anew.
func again(at, from syntax.Node) bool {
	for n := at.Parent(); n.Valid() && !within(from, n); n = n.Parent() {
		switch n.Kind() {
		case syntax.Loop:
			if !within(at, n.One(syntax.PartOver)) {
				return true
			}
		case syntax.Comprehension:
			if clauses := n.All(syntax.PartClauses); len(clauses) == 0 || !within(at, clauses[0].One(syntax.PartOver)) {
				return true
			}
		case syntax.Function, syntax.Lambda:
			if within(at, n.One(syntax.PartBody)) {
				return true
			}
		}
	}
	around := at.Parent()
	for up := around; up.Valid() && up.Kind() != syntax.Function && up.Kind() != syntax.Lambda; up = up.Parent() {
		around = up
	}
	return jumpsAfter(around, at)
}

// jumpsAfter reports whether control can jump away after a place, and so go
// back to a label in front of it. The tree does not say where a jump leads.
func jumpsAfter(n, at syntax.Node) bool {
	if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda || n.Span().End <= at.Span().End {
		return false
	}
	return n.Kind() == syntax.Opaque && n.Has(syntax.IsJumps) || slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return jumpsAfter(c, at) })
}

func (h holding) shared(c Constant) Constant {
	if calls := h.calls[c.At]; len(calls) > 0 {
		c.Shared = append(slices.Clone(c.Shared), calls...)
		var via map[syntax.Node]syntax.Node
		ensure := func() {
			if via == nil {
				via = maps.Clone(c.SharedVia)
				if via == nil {
					via = map[syntax.Node]syntax.Node{}
				}
			}
		}
		for _, use := range calls {
			loop, ok := h.routes[receiptKey{c.At, use}]
			if ok && loop.Valid() {
				if prev, had := c.SharedVia[use]; had && prev != loop {
					ensure()
					delete(via, use)
				} else if !had {
					ensure()
					via[use] = loop
				}
			} else if _, had := c.SharedVia[use]; had {
				ensure()
				delete(via, use)
			}
		}
		if via != nil {
			c.SharedVia = via
		}
	}
	inside := func(cs []Constant) []Constant {
		cs = slices.Clone(cs)
		for i := range cs {
			cs[i] = h.shared(cs[i])
		}
		return cs
	}
	if c.Items != nil {
		c.Keys, c.Items = inside(c.Keys), inside(c.Items)
	}
	return c
}

// name checks every use of a variable that holds one of several lists.
func (h holding) name(b Binding, decl syntax.Node, held []Constant, r useRoute) bool {
	seen := h.seen[b]
	if seen == nil {
		seen = map[seenKey]bool{}
		h.seen[b] = seen
	}
	held = slices.DeleteFunc(slices.Clone(held), func(c Constant) bool {
		return seen[seenKey{c.At, r.loop, r.mixed}]
	})
	if len(held) == 0 {
		return true
	}
	for _, c := range held {
		seen[seenKey{c.At, r.loop, r.mixed}] = true
	}
	index := h.words()
	for _, o := range index.that(b) {
		n := index.node(o)
		if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
			n = up
		}
		if !h.means(n, b, decl) {
			continue
		}
		if by, depth := target(n); by.Valid() && depth == 0 {
			continue // the name gets another value, and the list stays
		}
		if !h.use(n, held, r) {
			return false
		}
	}
	return true
}

// means reports whether a node reads a variable, or may read it.
func (h holding) means(n syntax.Node, b Binding, decl syntax.Node) bool {
	id := h.identity(n)
	switch {
	case id.Binding == b, id.Decl == decl, slices.Contains(id.Candidates, decl):
		return true
	case id.Outcome != Unknown || n.Kind() != syntax.Member || b.Scope.Kind() != syntax.Class:
		return false
	}
	return h.fileOf(n).sees(h.fileOf(b.Scope)) && h.holder(n.One(syntax.PartObject)).Outcome == Unknown
}

// use follows one value outwards from the place that reads it, for as long as
// it can be the list or a part of it.
func (h holding) use(at syntax.Node, held []Constant, r useRoute) bool {
	for {
		if by, _ := target(at); by.Valid() {
			return false
		}
		up := at.Parent()
		if !up.Valid() {
			return true
		}
		field := up.Kind() == syntax.Member && h.isField(held, up)
		if up.Kind() == syntax.Member && !field && h.copies(up, language.Record) {
			if !h.getsCopy(up) {
				return false
			}
			held = slices.DeleteFunc(slices.Clone(held), func(c Constant) bool { return !h.shares(c, true) })
		}
		if held = slices.DeleteFunc(slices.Clone(held), func(c Constant) bool { return !changes(c) }); len(held) == 0 {
			return true
		}
		switch up.Kind() {
		case syntax.Argument:
			h.received(up, slices.DeleteFunc(held, func(c Constant) bool { return !h.shares(c, true) }), r)
			return true
		case syntax.Member:
			if call := up.Parent(); call.Kind() == syntax.Call && call.One(syntax.PartCallee) == up {
				h.received(call, held, r)
				return true
			}
			if field {
				held = h.fields(held, up.One(syntax.PartName).Name())
			} // a method can change the list for as long as something has it
		case syntax.Index:
			if up.One(syntax.PartObject) != at {
				return true
			}
			if keys := up.All(syntax.PartKeys); len(keys) == 1 && keys[0].Kind() == syntax.Literal {
				held = selected(held, keys[0].Literal())
			} else if !slices.ContainsFunc(keys, func(k syntax.Node) bool { return k.Kind() == syntax.Range }) {
				held = items(held)
			}
		case syntax.OperatorNode:
			switch op := operator(up); op {
			case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce, syntax.OpDereference:
			case syntax.OpAddress, syntax.OpSend:
				return false
			case syntax.OpEq, syntax.OpNe, syntax.OpSame, syntax.OpNotSame, syntax.OpIdentity, syntax.OpNotIdentity, syntax.OpLooseEq, syntax.OpLooseNe, syntax.OpLt, syntax.OpLe,
				syntax.OpGt, syntax.OpGe, syntax.OpIn, syntax.OpNotIn, syntax.OpHasKey, syntax.OpNot:
				return true
			default:
				return !h.anyShares(items(held)) // a new list with the same items
			}
		case syntax.Conversion:
			switch up.Attr(syntax.AttrForm) {
			case "test", "format":
				return true
			}
			if up.One(syntax.PartPattern).Valid() {
				return false
			}
		case syntax.Call:
			h.received(up, held, r)
			return up.One(syntax.PartCallee) == at
		case syntax.Template, syntax.Range, syntax.Pattern, syntax.Module, syntax.Class:
			return true
		case syntax.Loop:
			_, item := up.IterationTargets()
			if up.One(syntax.PartOver) != at || !item.Valid() {
				return true
			}
			next := useRoute{loop: up}
			if r.loop.Valid() || r.mixed {
				next = useRoute{mixed: true}
			}
			return h.given(item, items(held), next, true)
		case syntax.Arm:
			if up.One(syntax.PartBody) != at {
				return true
			}
		case syntax.Branch:
			if up.One(syntax.PartSubject) == at {
				return !slices.ContainsFunc(up.All(syntax.PartArms), func(arm syntax.Node) bool {
					return slices.ContainsFunc(arm.All(syntax.PartPatterns), h.declares)
				})
			}
		case syntax.Block:
			if kids := up.All(syntax.PartItems); up.Has(syntax.DiscardsTail) || kids[len(kids)-1] != at {
				return true
			}
		case syntax.Try, syntax.Handler, syntax.Resource:
		case syntax.Lambda, syntax.Function:
			return up.One(syntax.PartBody) == at && !h.givesLast(up)
		case syntax.Binding:
			if up.Attr(syntax.AttrOp) != "" {
				return !h.anyShares(items(held))
			}
			values, targets := up.All(syntax.PartValues), up.All(syntax.PartTargets)
			if i := slices.Index(values, at); h.anyShares(held) && (i < 0 || len(values) != len(targets) || !h.given(targets[i], held, r, false)) {
				return false
			}
		case syntax.Collection:
		case syntax.Entry:
			switch {
			case up.Parent().Kind() == syntax.Import:
				return h.given(up.One(syntax.PartValue), held, r, false)
			case up.Attr(syntax.AttrSpread) != "":
				return !h.anyShares(items(held))
			case up.Parent().Kind() == syntax.Collection && up.One(syntax.PartValue) == at:
				held = opaqueOf(held)
			default:
				return !h.anyShares(held)
			}
		default:
			return false
		}
		at = up
	}
}

// given follows a list into the names that a target or an import binds.
// inLoop is true only for the loop's own iteration target.
func (h holding) given(t syntax.Node, held []Constant, r useRoute, inLoop bool) bool {
	if !t.Valid() || !h.anyShares(held) {
		return true
	}
	switch t.Kind() {
	case syntax.Name:
		var (
			b    Binding
			decl syntax.Node
		)
		if d := h.fileOf(t).saidAt(t); d != nil {
			b, decl = d.binding(h.fileOf(t).rules), d.node()
		} else {
			id := h.identity(t)
			if !id.Binding.Scope.Valid() {
				return false
			}
			b, decl = id.Binding, id.Decl
		}
		if r.loop.Valid() && !r.mixed {
			scope := r.loop.One(syntax.PartBody)
			if inLoop {
				scope = r.loop
			}
			if !within(decl, scope) {
				r = useRoute{mixed: true}
			}
		}
		return h.name(b, decl, held, r)
	case syntax.Binding:
		return all(t.All(syntax.PartTargets), func(n syntax.Node) bool { return h.given(n, held, r, inLoop) })
	case syntax.Entry: // the value beside its index
		return h.given(t.One(syntax.PartValue), held, r, inLoop)
	case syntax.Pattern:
		held = append(slices.Clone(held), items(held)...)
		if h.fileOf(t).saidAt(t) != nil {
			return false
		}
		return all(t.All(syntax.PartParts), func(n syntax.Node) bool { return h.given(n, held, r, inLoop) })
	}
	return false
}

func (h holding) received(call syntax.Node, held []Constant, r useRoute) {
	for _, c := range held {
		k := receiptKey{c.At, call}
		if !slices.Contains(h.calls[c.At], call) {
			h.calls[c.At] = append(h.calls[c.At], call)
			if r.loop.Valid() && !r.mixed {
				h.routes[k] = r.loop
			}
		} else if h.routes[k] != r.loop || r.mixed {
			delete(h.routes, k)
		}
	}
}

func (h holding) declares(n syntax.Node) bool {
	return h.fileOf(n).saidAt(n) != nil || slices.ContainsFunc(n.Children(), h.declares)
}

// givesLast reports whether the last expression of a function is its result.
func (h holding) givesLast(fn syntax.Node) bool {
	return h.fileOf(fn).rules.ReturnLast == language.Body ||
		fn.Kind() == syntax.Lambda && fn.Attr(syntax.AttrValue) == "last"
}

// changes reports whether a value can change without a new assignment: a collection,
// a value of unknown shape, or a tuple containing one.
func changes(c Constant) bool {
	if c.Items == nil {
		return c.opaque
	}
	return c.At.Attr(syntax.AttrForm) != "tuple" || slices.ContainsFunc(c.Items, changes)
}

// shares reports whether a name or call that gets a value can change something
// that the first holder sees. Some languages copy records or lists.
func (h holding) shares(c Constant, call bool) bool {
	if !changes(c) {
		return false
	}
	if h.copies(c.At, language.Record) && h.isRecord(c.At) || !call && h.copies(c.At, language.Collection) {
		return slices.ContainsFunc(c.Items, func(c Constant) bool { return h.shares(c, call) })
	}
	return true
}

// copies reports whether the language of a node copies what it assigns.
func (q *asker) copies(n syntax.Node, what language.Choice) bool {
	return slices.Contains(q.fileOf(n).rules.ValueCopies, what)
}

func (h holding) anyShares(cs []Constant) bool {
	return slices.ContainsFunc(cs, func(c Constant) bool { return h.shares(c, false) })
}

// isRecord reports whether a collection is a record itself, and no pointer to one.
func (h holding) isRecord(n syntax.Node) bool {
	return n.Attr(syntax.AttrForm) == "record" || h.recordType(n).Valid()
}

func items(cs []Constant) []Constant {
	return each(cs, func(Constant) int { return -1 })
}

// fields is what a name selects in each of several records, or any item if
// nothing says which one that is.
func (h holding) fields(cs []Constant, name string) []Constant {
	return each(cs, func(c Constant) int { return h.fieldOf(c, name) })
}

// fieldOf is the place of a field among the items of a record, or below zero.
func (h holding) fieldOf(c Constant, name string) int {
	if c.Items == nil {
		return -1
	}
	t := h.recordType(c.At)
	if len(c.Keys) > 0 && (t.Valid() || c.At.Attr(syntax.AttrForm) == "record") {
		for i, k := range slices.Backward(c.Keys) {
			if k.Literal.Value == name {
				return i
			}
		}
		return -1
	}
	if !t.Valid() {
		return -1
	}
	declared := slices.DeleteFunc(t.Children(), func(n syntax.Node) bool { return n.Kind() != syntax.Field })
	if len(declared) != len(c.Items) {
		return -1
	}
	return slices.IndexFunc(declared, func(n syntax.Node) bool { return n.Name() == name })
}

// isField reports whether a member is a field of what is held, and no method.
func (h holding) isField(held []Constant, member syntax.Node) bool {
	name := member.One(syntax.PartName).Name()
	if slices.ContainsFunc(held, func(c Constant) bool { return h.fieldOf(c, name) >= 0 }) {
		return true
	}
	if !h.copies(member, language.Record) {
		return false
	}
	id := h.identity(member)
	return id.Outcome == Definite && id.Decl.Kind() == syntax.Field
}

// getsCopy reports whether a method gets a copy of its object, and not a
// pointer to it.
func (h holding) getsCopy(member syntax.Node) bool {
	id := h.identity(member)
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Function {
		return false
	}
	receiver := id.Decl.One(syntax.PartReceiver)
	if !receiver.Valid() {
		return false
	}
	t := receiver.One(syntax.PartType)
	if !t.Valid() || t.Attr(syntax.AttrForm) == "pointer" {
		return false
	}
	of := h.identity(t)
	return of.Outcome == Definite && of.Decl.Kind() == syntax.Class && of.Decl.Name() == lastName(t) && of.Decl.Attr(syntax.AttrForm) != "alias" // an alias can stand for a pointer
}

// selected is the same for a key or a place that is written out.
func selected(cs []Constant, key syntax.LiteralValue) []Constant {
	return each(cs, func(c Constant) int {
		if len(c.Keys) > 0 {
			l := key.AsKey(c.At.Tree().Surface().Rules.MemberKeys)
			if !l.Complete {
				return -1
			}
			for i, k := range slices.Backward(c.Keys) {
				if k.Literal.Form == l.Form && k.Literal.Number == l.Number && k.Literal.Value == l.Value {
					return i
				}
			}
			return -1
		}
		if i, err := strconv.Atoi(key.Value); err == nil && key.Form == "number" && i >= 0 && i < len(c.Items) {
			return i
		}
		return -1
	})
}

func opaqueOf(cs []Constant) []Constant {
	out := slices.Clone(cs)
	for i := range out {
		out[i].opaque = true
	}
	return out
}

func each(cs []Constant, find func(Constant) int) []Constant {
	var out []Constant
	for _, c := range cs {
		if c.opaque {
			// A projection of an opaque value may still share its storage.
			out = append(out, c)
		} else if i := find(c); i < 0 {
			out = append(out, c.Items...)
		} else {
			out = append(out, c.Items[i])
		}
	}
	return out
}
