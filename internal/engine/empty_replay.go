package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type emptyLoopOutcome uint8

const (
	loopIndependent emptyLoopOutcome = iota
	loopEmptyOnEmpty
	loopRaisesOnEmpty
	loopUnknownOnEmpty
)

// acceptsEmptyCollection replays the empty collection [] against every modeled
// check and loop iterator in t. It succeeds only when at least one reachable
// check iterates or universally quantifies over v, no iterator over v fails
// when v is empty, and every modeled check on v still holds when v is empty.
// Any unmodeled or uncertain constraint yields Unknown.
type valueDepends func(from, on *graph.Value) query.Truth

func acceptsEmptyCollection(depends valueDepends, t *graph.Test, v *graph.Value) (answer, query.Truth) {
	if t == nil || v == nil || t.Skipped || v.Unknown {
		return answer{}, query.Unknown
	}
	if !t.ChecksClosed() {
		return answer{}, query.Unknown
	}
	if t.Reached(v) {
		return answer{}, query.Unknown
	}
	if v.Origin == nil || !v.Origin.Production {
		return answer{}, query.False
	}
	if fits := permitsLength(v, 0); fits != query.True {
		return answer{}, fits
	}
	// Fixed nonempty case sources (proven once/multiple without parameter
	// dependence) cannot produce an empty collection.
	if possible, known := graph.EmptyIteration(v); known && !possible {
		return answer{}, query.False
	}

	skipped := map[*graph.Check]bool{}
	for _, l := range t.Loops {
		switch loopEmptyBehavior(depends, l.Guard, v) {
		case loopRaisesOnEmpty:
			return answer{}, query.False
		case loopUnknownOnEmpty:
			return answer{}, query.Unknown
		case loopEmptyOnEmpty:
			for _, c := range l.Checks {
				skipped[c] = true
			}
		}
	}

	empty := answer{Kind: "collection", Raw: "[]"}
	hasVacuousCheck := false
	for _, c := range t.Checks {
		if t.IsIdle(c) {
			continue
		}
		if c.Kind == "condition" || c.Kind == "inert" {
			dep := checkDepends(depends, c, v)
			if dep != query.False {
				return answer{}, query.Unknown
			}
			continue
		}
		if skipped[c] {
			hasVacuousCheck = true
			continue
		}
		if len(c.Operands) > 0 && c.Operands[0].Kind == "quantifier" && len(c.Operands[0].Args) == 2 && iteratesEmpty(c.Operands[0].Args[0], v, 0) {
			switch universal(c) {
			case query.True:
				hasVacuousCheck = true
				continue
			case query.False:
				return answer{}, query.False
			default:
				return answer{}, query.Unknown
			}
		}
		dep := checkDepends(depends, c, v)
		if dep == query.False {
			continue
		}
		if dep == query.Unknown {
			return answer{}, query.Unknown
		}
		if len(c.Controls) > 0 {
			return answer{}, query.Unknown
		}
		switch replayEmptyCheck(c, v, empty) {
		case query.True:
			continue
		case query.False:
			return answer{}, query.False
		default:
			return answer{}, query.Unknown
		}
	}
	if !hasVacuousCheck {
		return answer{}, query.False
	}
	return empty, query.True
}

func loopEmptyBehavior(depends valueDepends, guard, v *graph.Value) emptyLoopOutcome {
	if guard == nil || v == nil {
		return loopIndependent
	}
	if guard.Unknown {
		return loopUnknownOnEmpty
	}
	if guard == v {
		return loopEmptyOnEmpty
	}
	switch guard.IterKind {
	case graph.IteratorPreserving:
		if len(guard.IterSources()) == 1 && iteratesEmpty(guard.IterSources()[0], v, 0) {
			return loopEmptyOnEmpty
		}
	case graph.IteratorShortest:
		for _, src := range guard.IterSources() {
			if iteratesEmpty(src, v, 0) {
				return loopEmptyOnEmpty
			}
		}
	case graph.IteratorStrictZip:
		hasV := false
		hasNonemptyPeer := false
		for _, src := range guard.IterSources() {
			if iteratesEmpty(src, v, 0) {
				hasV = true
				continue
			}
			if possible, known := graph.EmptyIteration(src); known && !possible {
				hasNonemptyPeer = true
			}
		}
		if hasV {
			if hasNonemptyPeer {
				return loopRaisesOnEmpty
			}
			return loopUnknownOnEmpty
		}
	case graph.IteratorUnknown:
		if depends(guard, v) != query.False {
			return loopUnknownOnEmpty
		}
	}
	dep := depends(guard, v)
	if dep == query.False {
		return loopIndependent
	}
	if dep == query.Unknown {
		return loopUnknownOnEmpty
	}
	// A literal collection containing v (e.g. [v, "other"]) still iterates its
	// own elements; checks inside the loop are NOT skipped and will be replayed.
	if guard.Kind == "collection" {
		return loopIndependent
	}
	return loopUnknownOnEmpty
}

func iteratesEmpty(iterable, v *graph.Value, depth int) bool {
	if iterable == nil || v == nil || iterable.Unknown || depth > 8 {
		return false
	}
	if iterable == v {
		return true
	}
	switch iterable.IterKind {
	case graph.IteratorPreserving:
		return len(iterable.IterSources()) == 1 && iteratesEmpty(iterable.IterSources()[0], v, depth+1)
	case graph.IteratorShortest:
		for _, src := range iterable.IterSources() {
			if iteratesEmpty(src, v, depth+1) {
				return true
			}
		}
	}
	return false
}

func universal(c *graph.Check) query.Truth {
	if len(c.Operands) == 0 || c.Operands[0].Kind != "quantifier" {
		return query.False
	}
	v := c.Operands[0]
	if v.Unknown || len(c.Controls) > 0 {
		return query.Unknown
	}
	positive := true
	switch c.Kind {
	case "truthy":
	case "falsy":
		positive = false
	case "equal", "not_equal":
		if len(c.Operands) != 2 {
			return query.Unknown
		}
		expected, ok := literal(c.Operands[1])
		if !ok || expected.Kind != "bool" {
			return query.Unknown
		}
		positive = (expected.Raw == "true") == (c.Kind == "equal")
	default:
		return query.Unknown
	}
	return truth((v.Name == "all") == positive)
}

func checkDepends(depends valueDepends, c *graph.Check, v *graph.Value) query.Truth {
	res := query.False
	for _, op := range c.Operands {
		switch depends(op, v) {
		case query.True:
			return query.True
		case query.Unknown:
			res = query.Unknown
		}
	}
	for _, ctrl := range c.Controls {
		switch depends(ctrl, v) {
		case query.True:
			return query.True
		case query.Unknown:
			res = query.Unknown
		}
	}
	return res
}

func replayEmptyCheck(c *graph.Check, v *graph.Value, empty answer) query.Truth {
	subj, p, ok := lower(c)
	if !ok || subj == nil || subj.Unknown {
		return query.Unknown
	}
	if subj == v {
		return p.eval(empty)
	}
	if graph.SizeOf(subj) == v {
		return p.eval(number(0))
	}
	return query.Unknown
}
