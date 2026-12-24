package engine

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func producer(t *graph.Test) *graph.Value {
	if len(t.Checks) == 0 || len(t.Checks[0].Operands) == 0 {
		return nil
	}
	if v, _, ok := lower(t.Checks[0]); ok && v != nil && v.Origin != nil {
		return v
	}
	return t.Checks[0].Operands[0]
}

func isolated(t *graph.Test) bool {
	v := producer(t)
	if v == nil || len(t.Operations) != 1 || t.Operations[0] != v.Origin || !closedCall(v.Origin) {
		return false
	}
	d, ok := requirements(t)
	return ok && d.subject == v && len(t.Paths) == 1
}
func compareCases(a, b *graph.Test, op string) query.Truth {
	if !a.Supports(producer(a)) || !b.Supports(producer(b)) {
		return query.Unknown
	}
	x, y := producer(a), producer(b)
	switch op {
	case "same_setup":
		if isolated(a) && isolated(b) {
			return query.True
		}
		return query.Unknown
	}
	if x == nil || y == nil || x.Origin == nil || y.Origin == nil {
		return query.Unknown
	}
	switch op {
	case "same_operation":
		if x.Origin.Target == "" || y.Origin.Target == "" {
			return query.Unknown
		}
		return truth(x.Origin.Target == y.Origin.Target)
	case "distinct_inputs":
		switch equalInputs(x.Origin, y.Origin) {
		case query.True:
			return query.False
		case query.False:
			return query.True
		}
	}
	return query.Unknown
}
func bucket(t *graph.Test) string {
	v := producer(t)
	if v == nil || v.Kind != "call" || t.Skipped {
		return ""
	}
	// Resolved scalar calls can appear under aliases. Keep argument
	// literals out of this key so a family spans distinct inputs.
	if v.Origin != nil && v.Origin.Production && v.Origin.Target != "" && equalInputs(v.Origin, v.Origin) == query.True {
		return t.Path + "\x00target\x00" + v.Origin.Target
	}
	return t.Path + "\x00" + v.Shape()
}
func (edit *change) residual(left, right []*graph.Check) []*graph.Check {
	counts := map[string]int{}
	for _, c := range right {
		counts[edit.keys[c]]++
	}
	var out []*graph.Check
	for _, c := range left {
		key := edit.keys[c]
		if counts[key] == 0 {
			out = append(out, c)
		} else {
			counts[key]--
		}
	}
	return out
}

// A summarized write may leave an input reachable through another name.
// Only follow explicit containment, not arbitrary value dependencies.
type revisionWrites struct {
	on   map[*graph.Value]*graph.Operation
	open bool
}

func writtenInputs(tests ...*graph.Test) revisionWrites {
	var writes revisionWrites
	remaining := inputLimit
	var mark func(*graph.Value, *graph.Operation)
	mark = func(v *graph.Value, by *graph.Operation) {
		if v == nil || writes.open {
			return
		}
		if prior, seen := writes.on[v]; seen {
			if prior == nil || prior == by {
				return
			}
			by = nil
		}
		if remaining == 0 {
			writes.open = true
			return
		}
		remaining--
		if _, scalar := literal(v); scalar {
			return
		}
		if writes.on == nil {
			writes.on = make(map[*graph.Value]*graph.Operation)
		}
		writes.on[v] = by
		switch v.Kind {
		case "collection", "pair", "spread":
			for _, item := range v.Args {
				mark(item, by)
			}
		}
	}
	for _, test := range tests {
		for _, op := range test.Operations {
			for _, e := range op.Effects {
				mark(e.Subject, nil)
				by := op
				if len(test.Loops) != 0 {
					by = nil
				}
				for _, v := range e.Possible {
					mark(v, by)
				}
			}
		}
	}
	return writes
}

// Match a result across revisions by the operation and inputs, allowing its
// source offset to move. Unresolved dispatch must not become a resolved call
// or switch implementation modules during the comparison.
func sameSubject(a, b *graph.Value, written revisionWrites) bool {
	if written.open || a == nil || b == nil || a.Unknown || b.Unknown || a.Kind != b.Kind {
		return false
	}
	left, ok := operandKey([]*graph.Value{a}, written.on)
	right, valid := operandKey([]*graph.Value{b}, written.on)
	if !ok || !valid || left != right {
		return false
	}
	if a.Origin == nil || b.Origin == nil {
		return a.Origin == b.Origin && a.Kind == "id"
	}
	// A lowered quantifier can have a different arity from the call.
	return a.Origin.Name == b.Origin.Name && targetPath(a.Origin) == targetPath(b.Origin) && len(a.Origin.Arguments) == len(b.Origin.Arguments)
}

// targetPath is the module of a resolved target without its source offset.
func targetPath(op *graph.Operation) string {
	if i := strings.LastIndexByte(op.Target, ':'); i >= 0 {
		return op.Target[:i]
	}
	return op.Target
}

// An independent literal was replaced with either the same binding or a
// second, proven deterministic evaluation of the same production function.
func lostOracle(before, after *graph.Check, written revisionWrites) query.Truth {
	if before.Kind != "equal" || after.Kind != "equal" || len(after.Operands) != 2 || len(before.Controls)+len(after.Controls) > 0 {
		return query.Unknown
	}
	old, _, ok := lower(before)
	if !ok || old.Origin == nil {
		return query.Unknown
	}
	a, b := after.Operands[0], after.Operands[1]
	if !sameSubject(old, a, written) || b.Unknown {
		return query.Unknown
	}
	if a == b {
		return query.True
	}
	a, i, first := resultCall(a)
	b, j, second := resultCall(b)
	if !first || !second || i != j {
		return query.Unknown
	}
	// Separate receiver instances can hold different state, even for
	// the same implementation with identical explicit arguments.
	if a.MemberCall != b.MemberCall || a.MemberCall && a.Receiver != b.Receiver {
		return query.Unknown
	}
	x, y := a.Origin, b.Origin
	if y == nil || !x.Pure || !x.Total || !y.Pure || !y.Total || !x.Production || x.Target != y.Target || !alignedInputs(x, y) {
		return query.Unknown
	}
	for i, arg := range x.Arguments {
		other := y.Arguments[i]
		if arg == other && !arg.Unknown {
			continue
		}
		left, ok := literal(arg)
		right, ok2 := literal(other)
		if !ok || !ok2 || left != right {
			return query.Unknown
		}
	}
	return query.True
}

// A counterexample proves a difference, but a change from one exact
// expectation to another is incomparable. Establish inclusion separately.
func preserves(old, next domain, candidates []answer) query.Truth {
	sat, open := false, false
	for _, x := range candidates {
		if x.Kind != old.kind {
			continue
		}
		prior := old.replay(x)
		if prior == query.False {
			continue
		}
		sat = sat || prior == query.True
		if now := next.replay(x); now != query.True {
			if prior == query.True && now == query.False {
				return query.False
			}
			open = true
		}
	}
	if !sat || open {
		return query.Unknown
	}
	if old.kind == "number" || old.kind == "bool" {
		// candidates partitions the integer line at all comparison bounds
		// (including zero for truthiness) and enumerates both booleans.
		return query.True
	}
	for _, p := range old.checks {
		if p.op == "equal" {
			return query.True
		}
	}
	for _, q := range next.checks {
		covered := q.op == "present"
		for _, p := range old.checks {
			if p == q || old.kind == "text" && p.op == q.op && (p.op == "contains" && strings.Contains(p.want.Raw, q.want.Raw) || p.op == "excludes" && strings.Contains(q.want.Raw, p.want.Raw)) {
				covered = true
				break
			}
		}
		if !covered {
			return query.Unknown
		}
	}
	return query.True
}

func (proof *arena) replayChange(c *change, x answer, before bool) query.Truth {
	a, ok := requirements(c.before)
	if !ok {
		return query.Unknown
	}
	if before {
		return proof.checkedReplay(c.before, a.subject, x, a.replay(x))
	}
	b, ok := requirementsWithType(c.after, a.kind)
	if !ok || !sameSubject(a.subject, b.subject, proof.written) {
		return query.Unknown
	}
	return proof.checkedReplay(c.after, b.subject, x, b.replay(x))
}

// delta compares two revisions of a test. A check that looks removed may only
// be out of sight, so known is false when either side can hide one.
func (proof *arena) delta(before, after *graph.Test) (c *change, known bool) {
	if before.Skipped || before.Lang != after.Lang {
		return nil, true
	}
	if !before.ChecksClosed() || !after.ChecksClosed() {
		return nil, false
	}
	proof.written = writtenInputs(before, after)
	c = &change{before: before, after: after, keys: map[*graph.Check]string{}}
	for _, test := range []*graph.Test{before, after} {
		for _, check := range test.Checks {
			key := revisionCheckKey(check)
			if key == "" {
				// Empty sides need no matching. Otherwise the comparison
				// remains open, but facts about either revision still hold.
				c.keys = nil
				c.uncertainChecks = len(before.Checks) != 0 && len(after.Checks) != 0
				if !c.uncertainChecks {
					c.removed, c.added = before.Checks, after.Checks
				}
				c.uncertainValues = !after.Skipped && len(before.Checks) > 0
				return c, true
			}
			c.keys[check] = key
		}
	}
	c.removed = c.residual(before.Checks, after.Checks)
	c.added = c.residual(after.Checks, before.Checks)
	if after.Skipped || len(c.removed) == 0 {
		return c, true
	}
	c.uncertainValues = true
	a, ok := requirements(before)
	b, ok2 := requirementsWithType(after, a.kind)
	if !ok || !ok2 || !sameSubject(a.subject, b.subject, proof.written) {
		return c, true
	}
	values := candidates(a, b)
	if included := preserves(a, b, values); included != query.True {
		c.uncertainValues = included == query.Unknown
		return c, true
	}
	seen := map[answer]bool{}
	for _, x := range values {
		if seen[x] || a.replay(x) != query.False || b.replay(x) != query.True || len(x.Raw) > 4096 {
			continue
		}
		seen[x] = true
		if _, blocked := replayGapFor(proof, after, b.subject, x); blocked {
			continue
		}
		v := x.value()
		if y, valid := literal(v); valid && x == y {
			c.uncertainValues = false
			c.alternatives = []*graph.Value{v}
			return c, true
		}
	}
	// Failing to produce an example proves nothing. Reverse inclusion
	// establishes that the two revisions accept the same values.
	c.uncertainValues = preserves(b, a, values) != query.True
	return c, true
}
