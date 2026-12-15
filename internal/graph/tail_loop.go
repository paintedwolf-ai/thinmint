package graph

// A terminal loop can be reasoned about locally even when earlier setup
// contains opaque effects. Require the producer and loop at the same outer
// level, separated only by successful status checks on sibling results.
func (t *Test) markTail(block []instruction) {
	if t.Skipped || t.HasWrites || len(block) < 2 {
		return
	}
	last := block[len(block)-1]
	if last.op != "loop" || last.unknown || last.guard == nil || last.loop == nil {
		return
	}
	v := last.guard
	if v.Unknown || v.Killed || v.Origin == nil || v.Kind != "call" || v.Path != t.Path || t.opaqueUntil > v.Start {
		return
	}
	if v.Origin.Configuration != nil || len(v.Origin.Effects) > 0 {
		return
	}
	if iterations(v) != dynamic && GoResult(v) != "slice" {
		return
	}
	status := false
	for i := len(block) - 2; i >= 0; i-- {
		x := block[i]
		if x.operation == v.Origin {
			// A dynamic loop with no other check already has an ordinary
			// zero-iteration route. A typed slice supports a hypothetical empty
			// replacement even when its actual cardinality is opaque.
			if status || GoResult(v) == "slice" || len(t.Checks) > len(last.loop.Checks) {
				last.loop.Tail = true
			}
			return
		}
		c := x.check
		if c == nil || c.Kind != "equal" || len(c.Operands) != 2 {
			return
		}
		a, b := c.Operands[0], c.Operands[1]
		if a.Kind == "null" {
			a, b = b, a
		}
		if a.Kind != "slot" || a.Origin != v.Origin || a == v || b.Kind != "null" {
			return
		}
		status = true
	}
}
