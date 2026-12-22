package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func checksKey(t *graph.Test, shape bool) string {
	keys := make([]string, len(t.Checks))
	for i, c := range t.Checks {
		keys[i] = checkKey(c, shape)
	}
	slices.Sort(keys)
	return strings.Join(keys, "\x01")
}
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
func residual(left, right []*graph.Check) []*graph.Check {
	counts := map[string]int{}
	for _, c := range right {
		counts[checkKey(c, false)]++
	}
	var out []*graph.Check
	for _, c := range left {
		key := checkKey(c, false)
		if counts[key] == 0 {
			out = append(out, c)
		} else {
			counts[key]--
		}
	}
	return out
}

// Match a result across revisions by the operation and inputs, allowing its
// source offset to move. Unresolved dispatch must not become a resolved call
// or switch implementation modules during the comparison.
func sameSubject(a, b *graph.Value) bool {
	if a == nil || b == nil || a.Unknown || b.Unknown || a.Kind != b.Kind || a.Key() != b.Key() || len(a.Key()) > 4096 {
		return false
	}
	if a.Origin == nil || b.Origin == nil {
		return a.Origin == b.Origin && a.Kind == "id"
	}
	return a.Origin.Name == b.Origin.Name && targetPath(a.Origin) == targetPath(b.Origin)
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
func lostOracle(before, after *graph.Check) query.Truth {
	if before.Kind != "equal" || after.Kind != "equal" || len(after.Operands) != 2 || len(before.Controls)+len(after.Controls) > 0 {
		return query.Unknown
	}
	old, _, ok := lower(before)
	if !ok || old.Origin == nil {
		return query.Unknown
	}
	a, b := after.Operands[0], after.Operands[1]
	if !sameSubject(old, a) || b.Unknown {
		return query.Unknown
	}
	if a == b {
		return query.True
	}
	x, y := a.Origin, b.Origin
	if y == nil || !x.Pure || !x.Total || !y.Pure || !y.Total || !x.Production || x.Target != y.Target || len(x.Arguments) != len(y.Arguments) {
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
func preserves(old, next domain, candidates []answer) bool {
	sat := false
	for _, x := range candidates {
		if old.replay(x) == query.True {
			sat = true
			if next.replay(x) != query.True {
				return false
			}
		}
	}
	if !sat {
		return false
	}
	if old.kind == "number" || old.kind == "bool" {
		// candidates partitions the integer line at all comparison bounds
		// (including zero for truthiness) and enumerates both booleans.
		return true
	}
	for _, p := range old.checks {
		if p.op == "equal" {
			return true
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
			return false
		}
	}
	return true
}

func (c *change) replay(x answer, before bool) query.Truth {
	a, ok := requirements(c.before)
	if !ok {
		return query.Unknown
	}
	if before {
		return a.replay(x)
	}
	b, ok := requirementsWithType(c.after, a.kind)
	if !ok || !sameSubject(a.subject, b.subject) {
		return query.Unknown
	}
	return b.replay(x)
}

func delta(before, after *graph.Test) *change {
	if before.Skipped || !before.ChecksClosed() || !after.ChecksClosed() || before.Lang != after.Lang {
		return nil
	}
	c := &change{before: before, after: after, removed: residual(before.Checks, after.Checks), added: residual(after.Checks, before.Checks)}
	if after.Skipped || len(c.removed) == 0 {
		return c
	}
	a, ok := requirements(before)
	b, ok2 := requirementsWithType(after, a.kind)
	if !ok || !ok2 || !sameSubject(a.subject, b.subject) {
		return c
	}
	values := candidates(a, b)
	if !preserves(a, b, values) {
		return c
	}
	for _, x := range values {
		if a.replay(x) != query.False || b.replay(x) != query.True || len(x.Raw) > 4096 {
			continue
		}
		v := x.value()
		if y, valid := literal(v); valid && x == y {
			c.alternatives = []*graph.Value{v}
			break
		}
	}
	return c
}
