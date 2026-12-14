package engine

import (
	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
	"slices"
	"strings"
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
func delta(before, after *graph.Test) *change {
	if before.Skipped {
		return nil
	}
	c := &change{before: before, after: after, removed: residual(before.Checks, after.Checks), added: residual(after.Checks, before.Checks)}
	if before.Incomplete || after.Incomplete || after.Skipped {
		return c
	}
	a, ok := requirements(before)
	b, ok2 := requirements(after)
	if ok && ok2 && a.subject.Key() == b.subject.Key() {
		if b.kind == "" {
			b.kind = a.kind
		}
		for _, x := range candidates(a, b) {
			if a.replay(x) == query.False && b.replay(x) == query.True {
				v := x.value()
				if y, valid := literal(v); valid && x == y {
					c.alternatives = []*graph.Value{v}
					break
				}
			}
		}
	}
	return c
}
