package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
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
	return t.Checks[0].Operands[0]
}
func setup(t *graph.Test) string {
	var calls []string
	for _, op := range t.Operations {
		if slices.Contains(op.Results, producer(t)) {
			continue
		}
		calls = append(calls, op.Target+"|"+op.Name+"|"+valuesKey(op.Arguments, false))
	}
	return strings.Join(calls, "\x01")
}
func compareCases(a, b *graph.Test, op string) query.Truth {
	x, y := producer(a), producer(b)
	switch op {
	case "same_expression":
		return truth(checksKey(a, false) == checksKey(b, false))
	case "same_shape":
		return truth(checksKey(a, true) == checksKey(b, true))
	}
	if a.Incomplete || b.Incomplete {
		return query.Unknown
	}
	switch op {
	case "same_setup":
		return truth(setup(a) == setup(b))
	case "same_slice":
		return truth(checksKey(a, true) == checksKey(b, true) && setup(a) == setup(b) && len(a.Paths) == len(b.Paths))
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
		return truth(valuesKey(x.Args, false) != valuesKey(y.Args, false))
	}
	return query.Unknown
}
func bucket(t *graph.Test) string {
	v := producer(t)
	if v == nil || v.Kind != "call" || t.Skipped {
		return ""
	}
	return t.Path + "\x00" + v.Shape()
}
func swapped(p *casePair) (answer, bool) {
	x, ok := requirements(p.a)
	y, ok2 := requirements(p.b)
	if !ok || !ok2 || x.kind != y.kind || p.a.Incomplete || p.b.Incomplete {
		return answer{}, false
	}
	var first answer
	for _, v := range candidates(x, y) {
		if len(v.Raw) > 1900 || x.replay(v) != query.True || y.replay(v) != query.True {
			continue
		}
		if first.Kind == "" {
			first = v
		} else if first != v {
			return answer{"interchangeable " + first.Kind, first.Raw + " ↔ " + v.Raw}, true
		}
	}
	return answer{}, false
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
	path := func(op *graph.Operation) string {
		if i := strings.LastIndexByte(op.Target, ':'); i >= 0 {
			return op.Target[:i]
		}
		return op.Target
	}
	return a.Origin.Name == b.Origin.Name && path(a.Origin) == path(b.Origin)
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
	if before.Skipped || before.Incomplete || after.Incomplete || before.Lang != after.Lang {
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
