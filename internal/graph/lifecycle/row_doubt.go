package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// applyLoopDoubts attaches per-row cell doubts for a loop's constant table.
func (e *reader) applyLoopDoubts(t *Test, f *found, loop iteration, rows []Row, singleLoop bool) {
	var ownerBody syntax.Node
	if f.parent != nil {
		ownerBody = f.parent.body.body()
	}
	tableLocal := ownerBody.Valid() && loop.table.at.Valid() && within(loop.table.at, ownerBody)
	var (
		sharedChecked bool
		shared        map[syntax.Node]bool
	)
	for i := range rows {
		item := loop.table.consts[i]
		var all []CellDoubt
		e.collectDoubt(item, true, nil, &all)
		if len(all) == 0 {
			continue
		}
		if !sharedChecked {
			sharedChecked = true
			shared = sharedConstNodes(loop.table.consts)
		}
		for _, d := range all {
			part := d.Part
			if !part.Valid() {
				part = item.At
			}
			d.Shared = part.Valid() && shared[part]
			// Omit doubt at row start only when a fresh cell in a single local loop
			// is reached solely through this loop's own item.
			canOmit := tableLocal && singleLoop && d.Via == loop.at && !d.Shared && within(d.At, t.Body)
			if !canOmit {
				rows[i].Cells[0].Doubt = append(rows[i].Cells[0].Doubt, d)
			}
		}
	}
}

func (e *reader) attachRowDoubts(row *Row, item resolve.Constant, whole bool) bool {
	hasRowUse := false
	for _, use := range item.Shared {
		if !e.mayWrite(use, item) {
			continue
		}
		hasRowUse = true
		d := CellDoubt{At: doubtSite(use)}
		for j := range row.Cells {
			row.Cells[j].Doubt = append(row.Cells[j].Doubt, d)
		}
	}
	if hasRowUse {
		return true
	}
	for j := range row.Cells {
		c := &row.Cells[j]
		if whole && item.At == c.Value {
			e.collectDoubt(item, true, nil, &c.Doubt)
			continue
		}
		if !whole && j < len(item.Items) && item.Items[j].At == c.Value {
			e.collectDoubt(item.Items[j], true, nil, &c.Doubt)
			continue
		}
		found, ok := findConst(item, c.Value)
		if !ok && c.Value.Valid() && (c.Value.Kind() == syntax.Name || c.Value.Kind() == syntax.Member) {
			if resolved, rok := e.Constant(c.Value); rok {
				found, ok = findConst(item, resolved.At)
			}
		}
		if !ok {
			if e.anyMayChange(item) {
				return false
			}
			continue
		}
		e.collectDoubt(found, true, nil, &c.Doubt)
	}
	return true
}

// spineMayChange reports whether the root list/map itself may change shape,
// a nested row/cell receives a direct method call, or an item contains a
// back-pointer to the root.
func (e *reader) spineMayChange(root resolve.Constant) bool {
	if e.hasMayWrite(root) {
		return true
	}
	if slices.ContainsFunc(root.Keys, e.hasMayWrite) {
		return true
	}
	return slices.ContainsFunc(root.Keys, func(k resolve.Constant) bool { return hasAt(k, root.At) }) ||
		slices.ContainsFunc(root.Items, func(item resolve.Constant) bool { return hasAt(item, root.At) }) ||
		slices.ContainsFunc(root.Items, hasMethodCall)
}

func hasMethodCall(c resolve.Constant) bool {
	return slices.ContainsFunc(c.Shared, func(use syntax.Node) bool { return use.Kind() == syntax.Call }) ||
		slices.ContainsFunc(c.Keys, hasMethodCall) ||
		slices.ContainsFunc(c.Items, hasMethodCall)
}

// anyMayChange reports whether a value or any nested key/item may be written.
// Metadata such as column names must stay completely fixed.
func (e *reader) anyMayChange(c resolve.Constant) bool {
	return e.hasMayWrite(c) ||
		slices.ContainsFunc(c.Keys, e.anyMayChange) ||
		slices.ContainsFunc(c.Items, e.anyMayChange)
}

func (e *reader) hasMayWrite(c resolve.Constant) bool {
	for _, use := range c.Shared {
		if e.mayWrite(use, c) {
			return true
		}
	}
	return false
}

func hasAt(c resolve.Constant, target syntax.Node) bool {
	if !target.Valid() {
		return false
	}
	if c.At == target {
		return true
	}
	return slices.ContainsFunc(c.Keys, func(k resolve.Constant) bool { return hasAt(k, target) }) ||
		slices.ContainsFunc(c.Items, func(item resolve.Constant) bool { return hasAt(item, target) })
}

func doubtSite(use syntax.Node) syntax.Node {
	if use.Valid() && use.Kind() == syntax.Argument && use.Parent().Valid() {
		return use.Parent()
	}
	return use
}

// collectDoubt appends cell doubts for every writing use of c and its nested
// keys/items. Literals are never doubted directly.
func (e *reader) collectDoubt(c resolve.Constant, whole bool, shared map[syntax.Node]bool, out *[]CellDoubt) {
	if c.At.Valid() && c.At.Kind() == syntax.Literal {
		return
	}
	for _, use := range c.Shared {
		if !e.mayWrite(use, c) {
			continue
		}
		d := CellDoubt{At: doubtSite(use), Via: c.SharedVia[use], Shared: shared[c.At]}
		if !whole {
			d.Part = c.At
		}
		*out = append(*out, d)
	}
	for _, k := range c.Keys {
		e.collectDoubt(k, false, shared, out)
	}
	for _, item := range c.Items {
		e.collectDoubt(item, false, shared, out)
	}
}

// sharedConstNodes returns nodes that appear in more than one row item.
func sharedConstNodes(consts []resolve.Constant) map[syntax.Node]bool {
	counts := map[syntax.Node]int{}
	var mark func(c resolve.Constant, seen map[syntax.Node]bool)
	mark = func(c resolve.Constant, seen map[syntax.Node]bool) {
		if c.At.Valid() && c.At.Kind() != syntax.Literal && !seen[c.At] {
			seen[c.At] = true
			counts[c.At]++
		}
		for _, k := range c.Keys {
			mark(k, seen)
		}
		for _, item := range c.Items {
			mark(item, seen)
		}
	}
	for _, item := range consts {
		mark(item, map[syntax.Node]bool{})
	}
	var out map[syntax.Node]bool
	for at, n := range counts {
		if n > 1 {
			if out == nil {
				out = map[syntax.Node]bool{}
			}
			out[at] = true
		}
	}
	return out
}

func findConst(c resolve.Constant, at syntax.Node) (resolve.Constant, bool) {
	if !at.Valid() {
		return resolve.Constant{}, false
	}
	if c.At == at {
		return c, true
	}
	for _, k := range c.Keys {
		if got, ok := findConst(k, at); ok {
			return got, true
		}
	}
	for _, item := range c.Items {
		if got, ok := findConst(item, at); ok {
			return got, true
		}
	}
	return resolve.Constant{}, false
}
