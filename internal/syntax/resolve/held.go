package resolve

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// holding follows a list or record through every name that comes to stand for
// it or for a part of it.
type holding struct {
	*query
	calls map[syntax.Node][]syntax.Node // the calls that received each list or record
	seen  map[Binding]map[syntax.Node]bool
}

// receives gives a list, and each list inside it, the calls that got it. It is
// false if something else may change a part of it.
func (q evaluation) receives(b Binding, d *decl, c Constant) (Constant, bool) {
	h := holding{q.query, map[syntax.Node][]syntax.Node{}, map[Binding]map[syntax.Node]bool{}}
	if !h.name(b, d.node, []Constant{c}) {
		return Constant{}, false
	}
	return h.shared(c), true
}

// Kept lists the calls that get what a class writes in a field, or a list in it.
// It is false if other code may change that, or if it is no value of which the
// source shows all.
func (p *Program) Kept(field syntax.Node) (calls []syntax.Node, kept bool, assumed []Assumption) {
	q := evaluation{p.query()}
	f, value := q.fileOf(field), field.One(syntax.PartValue)
	if f == nil || !value.Valid() {
		return nil, false, nil
	}
	c, ok := q.shown(value)
	if d := f.declares(field); ok && d != nil {
		if !changes(c) {
			return nil, true, q.relied
		}
		h := holding{q.query, map[syntax.Node][]syntax.Node{}, map[Binding]map[syntax.Node]bool{}}
		kept = h.name(d.binding(f.rules), d.node, []Constant{c})
		for _, got := range h.calls {
			calls = append(calls, got...)
		}
	}
	return calls, kept, q.relied
}

// shown is a literal, a function, a type, or a list of such values.
func (q evaluation) shown(n syntax.Node) (Constant, bool) {
	c := Constant{At: n}
	switch n.Kind() {
	case syntax.Literal, syntax.Lambda:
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
			c.Keys = append(c.Keys, Constant{At: key, Literal: key.Literal()})
		}
		item, ok := q.shown(e.One(syntax.PartValue))
		if !ok {
			return c, false
		}
		c.Items = append(c.Items, item)
	}
	return c, true
}

func (h holding) shared(c Constant) Constant {
	if calls := h.calls[c.At]; len(calls) > 0 {
		c.Shared = append(slices.Clone(c.Shared), calls...)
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
func (h holding) name(b Binding, decl syntax.Node, held []Constant) bool {
	seen := h.seen[b]
	if seen == nil {
		seen = map[syntax.Node]bool{}
		h.seen[b] = seen
	}
	held = slices.DeleteFunc(slices.Clone(held), func(c Constant) bool { return seen[c.At] })
	if len(held) == 0 {
		return true
	}
	for _, c := range held {
		seen[c.At] = true
	}
	for _, n := range h.words().that(b) {
		if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
			n = up
		}
		if !h.means(n, b, decl) {
			continue
		}
		if by, depth := target(n); by.Valid() && depth == 0 {
			continue // the name gets another value, and the list stays
		}
		if !h.use(n, held) {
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
func (h holding) use(at syntax.Node, held []Constant) bool {
	for {
		if by, _ := target(at); by.Valid() {
			return false
		}
		if held = slices.DeleteFunc(slices.Clone(held), func(c Constant) bool { return !changes(c) }); len(held) == 0 {
			return true
		}
		up := at.Parent()
		if !up.Valid() {
			return true
		}
		switch up.Kind() {
		case syntax.Argument:
			h.received(up.Parent(), slices.DeleteFunc(held, func(c Constant) bool { return !h.shares(c, true) }))
			return true
		case syntax.Member:
			if call := up.Parent(); call.Kind() == syntax.Call && call.One(syntax.PartCallee) == up {
				h.received(call, held)
				return true
			}
			held = h.fields(held, up.One(syntax.PartName).Name())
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
			case syntax.OpEq, syntax.OpNe, syntax.OpSame, syntax.OpNotSame, syntax.OpLooseEq, syntax.OpLooseNe, syntax.OpLt, syntax.OpLe,
				syntax.OpGt, syntax.OpGe, syntax.OpCompare, syntax.OpIn, syntax.OpNotIn, syntax.OpHasKey, syntax.OpNot:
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
		case syntax.Template, syntax.Range, syntax.Pattern, syntax.Module, syntax.Class:
			return true
		case syntax.Loop:
			if up.One(syntax.PartOver) != at || h.byKey(up) {
				return true
			}
			return h.given(up.One(syntax.PartTarget), items(held))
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
			if kids := up.All(syntax.PartItems); kids[len(kids)-1] != at {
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
			if i := slices.Index(values, at); h.anyShares(held) && (i < 0 || len(values) != len(targets) || !h.given(targets[i], held)) {
				return false
			}
		case syntax.Entry:
			switch {
			case up.Parent().Kind() == syntax.Import:
				return h.given(up.One(syntax.PartValue), held)
			case up.Attr(syntax.AttrSpread) != "":
				return !h.anyShares(items(held))
			}
			return !h.anyShares(held)
		default:
			return false
		}
		at = up
	}
}

// given follows a list into the names that a target or an import binds.
func (h holding) given(t syntax.Node, held []Constant) bool {
	if !t.Valid() || !h.anyShares(held) {
		return true
	}
	switch t.Kind() {
	case syntax.Name:
		if d := h.fileOf(t).said[t]; d != nil {
			return h.name(d.binding(h.fileOf(t).rules), d.node, held)
		}
		id := h.identity(t)
		return id.Binding.Scope.Valid() && h.name(id.Binding, id.Decl, held)
	case syntax.Binding:
		return all(t.All(syntax.PartTargets), func(n syntax.Node) bool { return h.given(n, held) })
	case syntax.Entry: // the value beside its index
		return h.given(t.One(syntax.PartValue), held)
	case syntax.Pattern:
		held = append(slices.Clone(held), items(held)...)
		if h.fileOf(t).said[t] != nil {
			return false
		}
		return all(t.All(syntax.PartParts), func(n syntax.Node) bool { return h.given(n, held) })
	}
	return false
}

func (h holding) received(call syntax.Node, held []Constant) {
	for _, c := range held {
		if !slices.Contains(h.calls[c.At], call) {
			h.calls[c.At] = append(h.calls[c.At], call)
		}
	}
}

func (h holding) declares(n syntax.Node) bool {
	return h.fileOf(n).said[n] != nil || slices.ContainsFunc(n.Children(), h.declares)
}

// byKey reports whether a loop gives only the places of the items.
func (h holding) byKey(loop syntax.Node) bool {
	t := loop.One(syntax.PartTarget)
	if t.Valid() && t.Kind() == syntax.Binding {
		t = first(t.All(syntax.PartTargets))
	}
	binds := loop.Attr(syntax.AttrBinds)
	return binds == "key" || t.Valid() && t.Kind() != syntax.Entry && h.fileOf(loop).rules.LoopSingle == language.Key
}

// givesLast reports whether the last expression of a function is its result.
func (h holding) givesLast(fn syntax.Node) bool {
	switch h.fileOf(fn).rules.ReturnLast {
	case language.Body:
		return true
	case language.Lambda:
		return fn.Kind() == syntax.Lambda
	}
	return fn.Kind() == syntax.Lambda && fn.Attr(syntax.AttrValue) == "last"
}

// changes reports whether a value can change without a new assignment: a list,
// or a tuple that has one.
func changes(c Constant) bool {
	if c.Items == nil {
		return false
	}
	return c.At.Attr(syntax.AttrForm) != "tuple" || slices.ContainsFunc(c.Items, changes)
}

// shares reports whether a name or call that gets a value can change something
// that the first holder sees. Some languages copy records or lists.
func (h holding) shares(c Constant, call bool) bool {
	if !changes(c) {
		return false
	}
	copies := h.fileOf(c.At).rules.ValueCopies
	if slices.Contains(copies, language.Record) && h.isRecord(c.At) || !call && slices.Contains(copies, language.Collection) {
		return slices.ContainsFunc(c.Items, func(c Constant) bool { return h.shares(c, call) })
	}
	return true
}

func (h holding) anyShares(cs []Constant) bool {
	return slices.ContainsFunc(cs, func(c Constant) bool { return h.shares(c, false) })
}

// isRecord reports whether a collection is a record itself, and no pointer to one.
func (h holding) isRecord(n syntax.Node) bool {
	return n.Attr(syntax.AttrForm) == "record" || h.recordType(n).Valid()
}

// recordType is what declares the fields of a collection: a class or the type
// of a record. It is not Valid for anything else.
func (h holding) recordType(n syntax.Node) syntax.Node {
	t := n.One(syntax.PartType)
	if !t.Valid() {
		entry := n.Parent()
		if entry.Kind() != syntax.Entry || entry.Parent().Kind() != syntax.Collection || entry.One(syntax.PartKey) == n {
			return syntax.Node{}
		}
		if around := h.shape(entry.Parent()); around.Valid() {
			if args := around.All(syntax.PartArguments); len(args) > 0 {
				t = args[len(args)-1]
			}
		}
	}
	if !t.Valid() || t.Attr(syntax.AttrForm) == "pointer" {
		return syntax.Node{}
	}
	switch t = h.underlying(t); t.Attr(syntax.AttrForm) {
	case "record":
		return t
	case "named":
		if id := h.identity(t); id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
			return id.Decl
		}
	}
	return syntax.Node{}
}

func items(cs []Constant) []Constant {
	var out []Constant
	for _, c := range cs {
		out = append(out, c.Items...)
	}
	return out
}

// fields is what a name selects in each of several records, or any item if
// nothing says which one that is.
func (h holding) fields(cs []Constant, name string) []Constant {
	return each(cs, func(c Constant) int {
		if len(c.Keys) > 0 {
			return slices.IndexFunc(c.Keys, func(k Constant) bool { return k.Literal.Value == name })
		}
		t := h.recordType(c.At)
		if !t.Valid() {
			return -1
		}
		declared := slices.DeleteFunc(t.Children(), func(n syntax.Node) bool { return n.Kind() != syntax.Field })
		if len(declared) != len(c.Items) {
			return -1
		}
		return slices.IndexFunc(declared, func(n syntax.Node) bool { return n.Name() == name })
	})
}

// selected is the same for a key or a place that is written out.
func selected(cs []Constant, key syntax.LiteralValue) []Constant {
	return each(cs, func(c Constant) int {
		if len(c.Keys) > 0 {
			return slices.IndexFunc(c.Keys, func(k Constant) bool {
				return k.Literal.Form == key.Form && k.Literal.Number == key.Number && k.Literal.Value == key.Value
			})
		}
		if i, err := strconv.Atoi(key.Value); err == nil && key.Form == "number" && i >= 0 && i < len(c.Items) {
			return i
		}
		return -1
	})
}

func each(cs []Constant, find func(Constant) int) []Constant {
	var out []Constant
	for _, c := range cs {
		if i := find(c); i < 0 {
			out = append(out, c.Items...)
		} else {
			out = append(out, c.Items[i])
		}
	}
	return out
}
