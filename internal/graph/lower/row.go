package lower

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const unreadRegistrationReason = "the value computed while registering a row is not known"

// regEffect is one distinct non-pure registration cell expression shared across
// rows of a declaration, anchored at its enclosing top-level statement.
type regEffect struct {
	site syntax.Node
	stmt syntax.Node
}

// siblingRegistrationEffects precomputes distinct non-pure registration cell
// sites once per declaration so all-literal and cartesian tables avoid per-row
// sibling traversal.
func siblingRegistrationEffects(t *lifecycle.Test) []regEffect {
	if len(t.Rows) < 2 {
		return nil
	}
	root := t.Declaration.Tree().Root()
	rules := &t.Declaration.Tree().Surface().Rules
	seen := map[syntax.Node]bool{}
	var out []regEffect
	for i := range t.Rows {
		for _, c := range t.Rows[i].Cells {
			n := c.Value
			if !n.Valid() || n.Kind() == syntax.Literal || seen[n] {
				continue
			}
			seen[n] = true
			if isPureRegistrationValue(rules, n) {
				continue
			}
			var stmt syntax.Node
			if n.Tree() == root.Tree() {
				stmt = n
				for stmt.Parent().Valid() && stmt.Parent() != root {
					stmt = stmt.Parent()
				}
			}
			out = append(out, regEffect{site: n, stmt: stmt})
		}
	}
	return out
}

func recordSiblingEffect(t *trial, site syntax.Node) {
	t.unreadRegistration(unknown{
		at:     site,
		extent: graph.VariableExtent,
		reason: "the value computed while registering a sibling row is not known",
	})
}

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
		v = unreadRegistration(t.walker, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
	}
	s := &slot{at: t.nextSlot()}
	t.set(s, v)
	t.held[i] = s
}

func (t *trial) unreadRegistration(u unknown) *graph.Value {
	return unreadRegistration(t.walker, u)
}

func unreadRegistration(w *walker, u unknown) *graph.Value {
	v := u.value(w)
	call{walker: w, at: u.at}.reachable(v, v.Deps)
	return v
}

// isStoredRowCell reports whether a row cell lives outside a loop's range
// expression, so evaluating it at subtest start would read a later state.
func isStoredRowCell(c lifecycle.Cell) bool {
	if !c.Value.Valid() || c.Value.Kind() == syntax.Literal {
		return false
	}
	for p := c.Value.Parent(); p.Valid(); p = p.Parent() {
		if p.Kind() == syntax.Loop && within(c.Value, p.One(syntax.PartOver)) {
			return false
		}
		if p.Kind() == syntax.Function || p.Kind() == syntax.Lambda || p.Kind() == syntax.Binding {
			return true
		}
	}
	return true
}

// lateCellValue evaluates a cell from a stored table without reading variables
// or recording calls in the subtest's later state.
func lateCellValue(w *walker, n syntax.Node) *graph.Value {
	if !n.Valid() {
		return unreadRegistration(w, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
	}
	switch n.Kind() {
	case syntax.Literal:
		return w.eval(n)
	case syntax.OperatorNode:
		ops, operands := n.Ops(), n.All(syntax.PartOperands)
		if len(ops) == 1 && ops[0] == syntax.OpAddress && len(operands) == 1 && operands[0].Kind() == syntax.Collection {
			return lateCellValue(w, operands[0])
		}
		return unreadRegistration(w, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
	case syntax.Collection:
		form := n.Attr(syntax.AttrForm)
		var parts []*graph.Value
		for _, e := range n.All(syntax.PartEntries) {
			if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
				return unreadRegistration(w, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
			}
			val := lateCellValue(w, e.One(syntax.PartValue))
			key := e.One(syntax.PartKey)
			if !key.Valid() {
				parts = append(parts, val)
				continue
			}
			field, known := resolve.FieldKey(e, w.Identity)
			if !known {
				return unreadRegistration(w, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
			}
			if field {
				p := w.derived(e, pairKind, val)
				p.Name = key.Name()
				parts = append(parts, p)
				continue
			}
			parts = append(parts, w.pair(e, lateCellValue(w, key), val))
		}
		v := w.derived(n, collectionKind, parts...)
		v.Type, v.Name = collectionKind, form
		var a about
		w.layout(n, &a)
		a.instance = w.madeOf(n)
		w.about[v] = a
		least, most := w.size(v)
		v.Iterates(least, most)
		return v
	default:
		return unreadRegistration(w, unknown{at: n, extent: graph.VariableExtent, reason: unreadRegistrationReason})
	}
}

// A call that supplied the table is not a call made by the test.
func (t *trial) registrationValue(n syntax.Node) bool {
	return isPureRegistrationValue(t.rules, n)
}

func isPureRegistrationValue(rules *language.Rules, n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Literal, syntax.Name:
		return true
	case syntax.Lambda:
		if rules.ScopeDefaults == language.Around {
			for _, p := range n.All(syntax.PartParameters) {
				if d := p.One(syntax.PartDefault); d.Valid() && !isPureRegistrationValue(rules, d) {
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
		return v.Valid() && isPureRegistrationValue(rules, v)
	case syntax.Collection, syntax.Entry, syntax.Member, syntax.OperatorNode:
		for _, child := range n.Children() {
			if !isPureRegistrationValue(rules, child) {
				return false
			}
		}
		return true
	}
	return false
}

type rowSpecialization struct {
	slot  *slot
	prior *graph.Value
	at    int
	bound *graph.Value
}

func bindRow(w *walker, row *lifecycle.Row, held []*slot) []rowSpecialization {
	if row == nil {
		return nil
	}
	var specs []rowSpecialization
	params := make([]graph.Parameter, len(row.Cells))
	for i, c := range row.Cells {
		var v *graph.Value
		switch {
		case held == nil && isStoredRowCell(c):
			v = lateCellValue(w, c.Value)
		case held == nil || c.Value.Valid() && c.Value.Kind() == syntax.Literal:
			v = w.eval(c.Value)
		case held[i] != nil:
			v = w.now.env.get(held[i])
		}
		if v == nil {
			v = w.made(row.At, "id")
			v.Unknown = true
		}
		v = doubtCell(w, v, c)
		params[i] = graph.Parameter{Value: v, Name: c.Name}
		if key := c.Key; key != nil {
			params[i].MapEntry = key.Map.Valid()
			if sp, ok := (binder{w}).bindKey(&params[i], key, c.Value); ok {
				specs = append(specs, sp)
			}
		}
		if c.Target.Valid() {
			if sp, ok := (binder{w}).bindRowTarget(&params[i], c.Target, c.Key, v); ok {
				specs = append(specs, sp)
			}
		}
	}
	// Order only the identity projection. Bind in source order.
	if len(params) > 1 && params[0].Name != "" {
		slices.SortFunc(params, func(a, b graph.Parameter) int { return cmp.Compare(a.Name, b.Name) })
	}
	w.test.Parameters = params
	return specs
}

// Only specialize the loop item supplied by the loop, never a later write.
func (b binder) bindRowTarget(p *graph.Parameter, dst syntax.Node, k *lifecycle.LoopKey, v *graph.Value) (rowSpecialization, bool) {
	var matched *target
	for _, loop := range slices.Backward(b.targets) {
		if k != nil && loop.node == k.Loop {
			matched = loop
			break
		}
		if _, item := loop.node.IterationTargets(); item.Valid() && item == dst {
			matched = loop
			break
		}
	}
	if matched == nil {
		b.bind(dst, v)
		return rowSpecialization{}, false
	}
	name := dst
	if name.Kind() == syntax.Binding {
		name = name.One(syntax.PartTargets)
	}
	if name.Kind() != syntax.Name {
		b.bind(dst, v)
		return rowSpecialization{}, false
	}
	id := b.Identity(name).Binding
	if matched.item != nil && id.Scope.Valid() {
		s := b.slotOf(id)
		if cur, at, lost := b.now.env.last(s); len(lost) == 0 && cur == matched.item {
			b.bind(dst, v)
			return rowSpecialization{slot: s, prior: cur, at: at, bound: v}, true
		}
	}
	p.Value = b.made(dst, "id")
	p.Value.Unknown = true
	b.test.RowKind = graph.UnidentifiedRows
	b.test.LiteralRowHash = nil
	b.unknown(unknown{reason: "the loop item at registration is not established", at: dst, extent: graph.VariableExtent})
	return rowSpecialization{}, false
}

// A resolved item can come from a different literal. Never borrow its
// enclosing key or evaluate a key expression again at registration.
func (b binder) bindKey(p *graph.Parameter, k *lifecycle.LoopKey, item syntax.Node) (rowSpecialization, bool) {
	if p.MapEntry {
		entry := item.Parent()
		if !entry.Valid() || entry.Kind() != syntax.Entry || entry.Parent() != k.Map || entry.One(syntax.PartValue) != item {
			return rowSpecialization{}, false
		}
		key := entry.One(syntax.PartKey)
		if !key.Valid() || key.Kind() != syntax.Literal || !key.Literal().Complete {
			return rowSpecialization{}, false
		}
		p.Key = b.writtenLiteral(key)
		if !k.Target.Valid() {
			return rowSpecialization{}, false
		}
	}
	// Only specialize the value supplied by the loop, never a later write.
	for _, loop := range slices.Backward(b.targets) {
		if loop.node != k.Loop {
			continue
		}
		id := b.Identity(k.Target).Binding
		if loop.key == nil || !id.Scope.Valid() {
			break
		}
		s := b.slotOf(id)
		cur, at, lost := b.now.env.last(s)
		if len(lost) != 0 || cur != loop.key {
			break
		}
		if !p.MapEntry {
			p.Key = b.literal(k.Target, syntax.LiteralValue{Form: "number", Value: strconv.Itoa(k.Position), Complete: true})
		}
		b.bind(k.Target, p.Key)
		return rowSpecialization{slot: s, prior: cur, at: at, bound: p.Key}, true
	}
	b.test.RowKind = graph.UnidentifiedRows
	b.test.LiteralRowHash = nil
	b.unknown(unknown{reason: "the loop key at registration is not established", at: k.Target, extent: graph.VariableExtent})
	return rowSpecialization{}, false
}

// doubtCell applies cell-level mutation doubt recorded during lifecycle
// discovery. Value-copied records keep scalar sibling fields known.
func doubtCell(w *walker, v *graph.Value, c lifecycle.Cell) *graph.Value {
	if len(c.Doubt) == 0 || v == nil {
		return v
	}
	for _, d := range c.Doubt {
		if d.Replaced {
			at := c.Value
			if !at.Valid() {
				at = d.At
			}
			u := w.made(at, "id")
			u.Unknown = true
			return u
		}
		by := w.made(d.At, "id")
		by.Unknown = true
		if d.Part.Valid() && d.Part != c.Value {
			if target := findPartValue(w, v, d.Part); target != nil {
				spread{&w.state}.mutation().given(target, by)
				continue
			}
		}
		s := w.temporary()
		w.set(s, v)
		spread{&w.state}.mutation().given(v, by)
		v = w.now.env.get(s)
	}
	return v
}

func findPartValue(w *walker, v *graph.Value, at syntax.Node) *graph.Value {
	if v == nil || !at.Valid() {
		return nil
	}
	if v.Span == spanOf(at) {
		return v
	}
	parts, _ := w.parts(v)
	for _, p := range parts {
		if got := findPartValue(w, p.value, at); got != nil {
			return got
		}
	}
	return nil
}
