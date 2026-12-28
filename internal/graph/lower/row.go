package lower

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A table takes its inputs at the statement that supplies them. A later
// statement may itself run before setup, for example a conditional skip.
func (t *trial) registrationInputs(root syntax.Node) map[syntax.Node][]int {
	if t.row == nil {
		return nil
	}
	var inputs map[syntax.Node][]int
	for i, c := range t.row.Cells {
		n := c.Value
		if n.Valid() && n.Kind() == syntax.Literal {
			continue
		}
		if t.held == nil {
			t.held = make([]*slot, len(t.row.Cells))
		}
		if !n.Valid() || n.Tree() != root.Tree() {
			t.captureCell(i)
			continue
		}
		for n.Parent().Valid() && n.Parent() != root {
			n = n.Parent()
		}
		if inputs == nil {
			inputs = make(map[syntax.Node][]int)
		}
		inputs[n] = append(inputs[n], i)
	}
	return inputs
}

// A later write can mutate an object through an alias but cannot replace
// the reference held by the row.
func (t *trial) captureCell(i int) {
	n := t.row.Cells[i].Value
	var v *graph.Value
	if n.Valid() && t.registrationValue(n) {
		v = t.eval(n)
	} else {
		if !n.Valid() {
			n = t.row.At
		}
		v = t.unreadRegistration(unknown{at: n, extent: graph.VariableExtent, reason: "the value computed while registering a row is not known"})
	}
	s := &slot{at: t.nextSlot()}
	t.set(s, v)
	t.held[i] = s
}

func (t *trial) unreadRegistration(u unknown) *graph.Value {
	v := u.value(t.walker)
	call{walker: t.walker, at: u.at}.reachable(v, v.Deps)
	return v
}

// A call that supplied the table is not a call made by the test.
func (t *trial) registrationValue(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Literal, syntax.Name:
		return true
	case syntax.Lambda:
		if t.rules.ScopeDefaults == language.Around {
			for _, p := range n.All(syntax.PartParameters) {
				if d := p.One(syntax.PartDefault); d.Valid() && !t.registrationValue(d) {
					return false
				}
			}
		}
		return true
	case syntax.Conversion:
		if !n.Has(syntax.IsErased) {
			return false
		}
		v := n.One(syntax.PartValue)
		return v.Valid() && t.registrationValue(v)
	case syntax.Collection, syntax.Entry, syntax.Member, syntax.OperatorNode:
		for _, child := range n.Children() {
			if !t.registrationValue(child) {
				return false
			}
		}
		return true
	}
	return false
}

func (w *walker) bindRow(row *lifecycle.Row, held []*slot) {
	if row == nil {
		return
	}
	params := make([]graph.Parameter, len(row.Cells))
	for i, c := range row.Cells {
		var v *graph.Value
		switch {
		case held == nil || c.Value.Valid() && c.Value.Kind() == syntax.Literal:
			v = w.eval(c.Value)
		case held[i] != nil:
			v = w.now.env.get(held[i])
		}
		if v == nil {
			v = w.made(row.At, "id")
			v.Unknown = true
		}
		params[i] = graph.Parameter{Value: v, Name: c.Name}
		if key := c.Key; key != nil {
			params[i].MapEntry = key.Map.Valid()
			binder{w}.bindKey(&params[i], key, c.Value)
		}
		if c.Target.Valid() {
			w.bind(c.Target, v)
		}
	}
	// Order only the identity projection. Bind in source order.
	if len(params) > 1 && params[0].Name != "" {
		slices.SortFunc(params, func(a, b graph.Parameter) int { return cmp.Compare(a.Name, b.Name) })
	}
	w.test.Parameters = params
}

// A resolved item can come from a different literal. Never borrow its
// enclosing key or evaluate a key expression again at registration.
func (b binder) bindKey(p *graph.Parameter, k *lifecycle.LoopKey, item syntax.Node) {
	if p.MapEntry {
		entry := item.Parent()
		if !entry.Valid() || entry.Kind() != syntax.Entry || entry.Parent() != k.Map || entry.One(syntax.PartValue) != item {
			return
		}
		key := entry.One(syntax.PartKey)
		if !key.Valid() || key.Kind() != syntax.Literal || !key.Literal().Complete {
			return
		}
		p.Key = b.writtenLiteral(key)
		if !k.Target.Valid() {
			return
		}
	}
	// Only specialize the value supplied by the loop, never a later write.
	for _, loop := range slices.Backward(b.targets) {
		if loop.node != k.Loop {
			continue
		}
		id := b.Identity(k.Target).Binding
		if loop.key == nil || !id.Scope.Valid() || b.now.env.kept(b.slotOf(id)) != loop.key {
			break
		}
		if !p.MapEntry {
			p.Key = b.literal(k.Target, syntax.LiteralValue{Form: "number", Value: strconv.Itoa(k.Position), Complete: true})
		}
		b.bind(k.Target, p.Key)
		return
	}
	b.test.RowKind = graph.UnidentifiedRows
	b.test.LiteralRowHash = nil
	b.unknown(unknown{reason: "the loop key at registration is not established", at: k.Target, extent: graph.VariableExtent})
}
