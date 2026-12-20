package engine

import (
	"strings"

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
// when v is empty (e.g. zip(..., strict=True) with a nonempty peer), and every
// modeled check on v still holds when v is empty. Any unmodeled or uncertain
// constraint yields Unknown.
func (a *arena) acceptsEmptyCollection(t *graph.Test, v *graph.Value) (answer, query.Truth) {
	if t == nil || v == nil || t.Skipped || v.Unknown {
		return answer{}, query.Unknown
	}
	if t.Widest() > graph.VariableExtent || !t.ChecksClosed() {
		return answer{}, query.Unknown
	}
	if t.Reached(v) {
		return answer{}, query.Unknown
	}
	if v.Origin == nil || !v.Origin.Production {
		return answer{}, query.False
	}
	// Distinguish fixed nonempty case generators (e.g. a zero-argument helper
	// returning a constant range or literal collection) from production results.
	if possible, known := graph.EmptyIteration(v); known && !possible && len(v.Origin.Arguments) == 0 {
		return answer{}, query.False
	}

	skipped := map[*graph.Check]bool{}
	for _, l := range t.Loops {
		switch a.loopEmptyBehavior(l.Guard, v) {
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
		if c.Idle {
			continue
		}
		if c.Kind == "condition" || c.Inert {
			dep := a.checkDepends(c, v)
			if dep != query.False {
				return answer{}, query.Unknown
			}
			continue
		}
		if skipped[c] {
			hasVacuousCheck = true
			continue
		}
		if len(c.Operands) > 0 && c.Operands[0].Kind == "quantifier" && len(c.Operands[0].Args) == 2 && iteratesOver(c.Operands[0].Args[0], v, 0) {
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
		dep := a.checkDepends(c, v)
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

func (a *arena) loopEmptyBehavior(guard, v *graph.Value) emptyLoopOutcome {
	if guard == nil || v == nil {
		return loopIndependent
	}
	if guard.Unknown {
		return loopUnknownOnEmpty
	}
	if iteratesOver(guard, v, 0) {
		return loopEmptyOnEmpty
	}
	if guard.Kind == "call" && (guard.Origin == nil || guard.Origin.Target == "") {
		if outcome, matched := zipEmptyBehavior(guard, v); matched {
			return outcome
		}
	}
	dep := a.depends(guard, v)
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

func zipEmptyBehavior(guard, v *graph.Value) (emptyLoopOutcome, bool) {
	if guard.Name == "zip" {
		hasV := false
		strictMode := "false"
		hasNonemptyPeer := false
		for _, arg := range guard.Args {
			raw := strings.TrimSpace(arg.Raw)
			if strings.HasPrefix(raw, "*") {
				return loopUnknownOnEmpty, true
			}
			if eq := strings.IndexByte(raw, '='); eq > 0 {
				key := strings.TrimSpace(raw[:eq])
				val := strings.TrimSpace(raw[eq+1:])
				if key == "strict" {
					switch val {
					case "True":
						strictMode = "true"
					case "False":
						strictMode = "false"
					default:
						strictMode = "unknown"
					}
					continue
				}
				return loopUnknownOnEmpty, true
			}
			if iteratesOver(arg, v, 0) {
				hasV = true
				continue
			}
			if possible, known := graph.EmptyIteration(arg); known && !possible {
				hasNonemptyPeer = true
			}
		}
		if !hasV {
			return loopIndependent, false
		}
		switch strictMode {
		case "true":
			if hasNonemptyPeer {
				return loopRaisesOnEmpty, true
			}
			return loopUnknownOnEmpty, true
		case "false":
			return loopEmptyOnEmpty, true
		default:
			return loopUnknownOnEmpty, true
		}
	}
	if dot := strings.LastIndexByte(guard.Name, '.'); dot >= 0 && guard.Name[dot+1:] == "zip" {
		if len(guard.Deps) > 0 && iteratesOver(guard.Deps[0], v, 0) {
			return loopEmptyOnEmpty, true
		}
		if len(guard.Args) >= 1 && iteratesOver(guard.Args[0], v, 0) {
			return loopEmptyOnEmpty, true
		}
	}
	return loopIndependent, false
}

func (a *arena) checkDepends(c *graph.Check, v *graph.Value) query.Truth {
	res := query.False
	for _, op := range c.Operands {
		switch a.depends(op, v) {
		case query.True:
			return query.True
		case query.Unknown:
			res = query.Unknown
		}
	}
	for _, ctrl := range c.Controls {
		switch a.depends(ctrl, v) {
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

func iteratesOver(iterable, v *graph.Value, depth int) bool {
	if iterable == nil || v == nil || iterable.Unknown || depth > 8 {
		return false
	}
	if iterable == v {
		return true
	}
	if iterable.Kind != "call" {
		return false
	}
	if iterable.Origin != nil && iterable.Origin.Target != "" {
		return false
	}
	switch iterable.Name {
	case "iter", "enumerate", "reversed", "list", "tuple", "sorted", "set",
		"Object.entries", "Object.keys", "Object.values":
		return len(iterable.Args) == 1 && iteratesOver(iterable.Args[0], v, depth+1)
	}
	if dot := strings.LastIndexByte(iterable.Name, '.'); dot >= 0 {
		switch iterable.Name[dot+1:] {
		case "iter", "into_iter", "copied", "cloned", "enumerate", "rev", "map", "filter", "values", "keys", "entries":
			if len(iterable.Deps) > 0 && iteratesOver(iterable.Deps[0], v, depth+1) {
				return true
			}
			if len(iterable.Args) == 1 && iteratesOver(iterable.Args[0], v, depth+1) {
				return true
			}
		}
	}
	return false
}
