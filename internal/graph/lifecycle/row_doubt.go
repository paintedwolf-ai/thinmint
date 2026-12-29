package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// applyLoopDoubts attaches per-row cell doubts for a loop's constant table.
func applyLoopDoubts(e *reader, t *Test, f *found, loop iteration, rows []Row, singleLoop bool) {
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
		markLateOpaque(e, &rows[i], item, true)
		visitDoubt(e, item, true, func(d CellDoubt, via syntax.Node) {
			if !sharedChecked {
				sharedChecked = true
				shared = sharedConstNodes(loop.table.consts)
			}
			part := d.Part
			if !part.Valid() {
				part = item.At
			}
			isShared := part.Valid() && shared[part]
			// Omit doubt at row start only when a fresh cell in a single local loop
			// is reached solely through this loop's own item.
			canOmit := tableLocal && singleLoop && via == loop.at && !isShared && freshCell(e, part) && within(d.At, t.Body)
			if !canOmit {
				rows[i].Cells[0].Doubt = append(rows[i].Cells[0].Doubt, d)
			}
		})
	}
}

// markLateOpaque flags cells whose constant contains a call or non-fresh
// address expression so lowering will not re-evaluate them at subtest start.
func markLateOpaque(e *reader, row *Row, item resolve.Constant, whole bool) {
	for j := range row.Cells {
		c := &row.Cells[j]
		if got, ok := cellConst(e, item, *c, j, whole); ok {
			c.Opaque = hasLateOpaque(e, got)
		}
	}
}

func cellConst(e *reader, item resolve.Constant, c Cell, j int, whole bool) (resolve.Constant, bool) {
	if whole && item.At == c.Value {
		return item, true
	}
	if !whole && j < len(item.Items) && item.Items[j].At == c.Value {
		return item.Items[j], true
	}
	if found, ok := findConst(item, c.Value); ok {
		return found, true
	}
	if c.Value.Valid() && (c.Value.Kind() == syntax.Name || c.Value.Kind() == syntax.Member) {
		if resolved, ok := e.Constant(c.Value); ok {
			return findConst(item, resolved.At)
		}
	}
	return resolve.Constant{}, false
}

// hasLateOpaque reports whether a stored table cell contains a call or an
// address expression that may resolve differently at subtest start.
// Unary & of a plain name or of a fresh collection stays known.
func hasLateOpaque(e *reader, c resolve.Constant) bool {
	if c.At.Valid() {
		switch c.At.Kind() {
		case syntax.Call:
			return true
		case syntax.Function, syntax.Lambda:
			return false
		case syntax.OperatorNode:
			ops, operands := c.At.Ops(), c.At.All(syntax.PartOperands)
			if len(ops) == 1 && ops[0] == syntax.OpAddress && len(operands) == 1 {
				if operands[0].Kind() == syntax.Name {
					return false
				}
				return !freshCell(e, c.At)
			}
		}
	}
	return slices.ContainsFunc(c.Keys, func(k resolve.Constant) bool { return hasLateOpaque(e, k) }) ||
		slices.ContainsFunc(c.Items, func(item resolve.Constant) bool { return hasLateOpaque(e, item) })
}

// freshCell reports whether n is written out as a new value each time it is
// evaluated, containing only literals, nested fresh collections, or function
// literals (never calls, names referencing other values, or &name).
func freshCell(e *reader, n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.OperatorNode {
		ops, operands := n.Ops(), n.All(syntax.PartOperands)
		if len(ops) == 1 && ops[0] == syntax.OpAddress && len(operands) == 1 && operands[0].Kind() == syntax.Collection {
			return freshCell(e, operands[0])
		}
		return false
	}
	switch n.Kind() {
	case syntax.Literal:
		return n.Literal().Complete
	case syntax.Lambda, syntax.Function:
		return true
	case syntax.Collection:
	default:
		return false
	}
	for _, entry := range n.All(syntax.PartEntries) {
		if entry.Kind() != syntax.Entry || entry.Attr(syntax.AttrSpread) != "" {
			return false
		}
		if key := entry.One(syntax.PartKey); key.Valid() {
			field, known := resolve.FieldKey(entry, e.entryIdentity)
			if !known || !field && !freshCell(e, key) {
				return false
			}
		}
		if !freshCell(e, entry.One(syntax.PartValue)) {
			return false
		}
	}
	return true
}

func attachRowDoubts(e *reader, row *Row, item resolve.Constant, targets []syntax.Node, whole bool) bool {
	markLateOpaque(e, row, item, whole)
	var rowDoubts []CellDoubt
	for _, use := range item.Shared {
		if !e.mayWrite(use, item) {
			continue
		}
		rowDoubts = append(rowDoubts, CellDoubt{At: doubtSite(use), Replaced: !whole})
	}
	if len(rowDoubts) > 0 {
		for j := range row.Cells {
			row.Cells[j].Doubt = append(row.Cells[j].Doubt, rowDoubts...)
		}
		if !whole {
			for j := len(row.Cells); j < len(targets); j++ {
				row.Cells = append(row.Cells, Cell{
					Target: targets[j],
					Doubt:  slices.Clone(rowDoubts),
				})
			}
		}
		return true
	}
	for j := range row.Cells {
		c := &row.Cells[j]
		found, ok := cellConst(e, item, *c, j, whole)
		if !ok {
			if anyMayChange(e, item) {
				return false
			}
			continue
		}
		collectDoubt(e, found, true, &c.Doubt)
	}
	return true
}

// spineMayChange reports whether the root list/map itself may change shape or
// contains a back-pointer to the root.
func spineMayChange(e *reader, root resolve.Constant) bool {
	if hasMayWrite(e, root) {
		return true
	}
	if slices.ContainsFunc(root.Keys, func(k resolve.Constant) bool { return hasMayWrite(e, k) }) {
		return true
	}
	return slices.ContainsFunc(root.Keys, func(k resolve.Constant) bool { return hasAt(k, root.At) }) ||
		slices.ContainsFunc(root.Items, func(item resolve.Constant) bool { return hasAt(item, root.At) })
}

// anyMayChange reports whether a value or any nested key/item may be written.
// Metadata such as column names must stay completely fixed.
func anyMayChange(e *reader, c resolve.Constant) bool {
	return hasMayWrite(e, c) ||
		slices.ContainsFunc(c.Keys, func(k resolve.Constant) bool { return anyMayChange(e, k) }) ||
		slices.ContainsFunc(c.Items, func(item resolve.Constant) bool { return anyMayChange(e, item) })
}

func hasMayWrite(e *reader, c resolve.Constant) bool {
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
func collectDoubt(e *reader, c resolve.Constant, whole bool, out *[]CellDoubt) {
	visitDoubt(e, c, whole, func(d CellDoubt, _ syntax.Node) {
		*out = append(*out, d)
	})
}

// visitDoubt visits each cell doubt and its unique loop route (if any) for
// every writing use of c and its nested keys/items. Literals are never doubted
// directly.
func visitDoubt(e *reader, c resolve.Constant, whole bool, visit func(d CellDoubt, via syntax.Node)) {
	if c.At.Valid() && c.At.Kind() == syntax.Literal {
		return
	}
	for _, use := range c.Shared {
		if !e.mayWrite(use, c) {
			continue
		}
		d := CellDoubt{At: doubtSite(use)}
		if !whole {
			d.Part = c.At
		}
		visit(d, c.SharedVia[use])
	}
	for _, k := range c.Keys {
		visitDoubt(e, k, false, visit)
	}
	for _, item := range c.Items {
		visitDoubt(e, item, false, visit)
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
