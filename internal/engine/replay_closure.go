package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// replayGap is a use of the observed value that replay cannot evaluate.
type replayGap struct {
	at     graph.Span
	reason string
}

func (g replayGap) String() string {
	return fmt.Sprintf("%s at line %d", g.reason, g.at.Line)
}

// replayGapFor looks for an operation that may receive subject and could reject
// a candidate of the given kind. Checks are left out because replay evaluates
// them. A witness is validated only without a gap.
func replayGapFor(a *arena, t *graph.Test, subject *graph.Value, kind string) (replayGap, bool) {
	checked := map[*graph.Value]bool{}
	for _, c := range t.Checks {
		for _, v := range c.Operands {
			checked[v] = true
		}
	}
	for _, v := range t.Values {
		if v == subject || checked[v] || acceptsAnyInput(v, kind) || siblingResult(v, subject) || !mayReceive(a, v, subject) {
			continue
		}
		return replayGap{v.Span, "an operation that may receive the result and could fail"}, true
	}
	for _, op := range t.Operations {
		if len(op.Results) > 0 || inlinedHelper(op) {
			continue
		}
		for _, arg := range op.Arguments {
			if mayReceive(a, arg, subject) {
				return replayGap{op.Span, "an effect that may receive the result"}, true
			}
		}
	}
	return replayGap{}, false
}

// mayReceive reports whether subject can reach v. An unknown route counts. A
// value that subject was computed from came first and cannot receive it.
func mayReceive(a *arena, v, subject *graph.Value) bool {
	switch a.depends(v, subject) {
	case query.True:
		return true
	case query.False:
		return false
	}
	return a.depends(subject, v) != query.True
}

// siblingResult reports another result bound by the statement that produced
// subject. Unpacking subject later is a separate operation and can fail.
func siblingResult(v, subject *graph.Value) bool {
	return v.Kind == "slot" && v.Origin != nil && v.Origin == subject.Origin && v.Path == subject.Path && v.Start <= subject.Start
}

// acceptsAnyInput lists the derived values that every candidate of a kind can
// produce without failing. Their own consumers are examined separately.
func acceptsAnyInput(v *graph.Value, kind string) bool {
	if v.Unknown {
		return false
	}
	switch v.Kind {
	case "id", "collection", "pair", "text":
		return true
	case "element":
		return kind == "text" || kind == "collection"
	case "expression":
		switch v.Name {
		case "interpolate", "==", "!=", "===", "!==", "is", "is not", "not", "!":
			return true
		case "&":
			// One operand takes an address. Two operands are arithmetic.
			return len(v.Args) == 1
		}
	case "call":
		return graph.SizeOf(v) != nil || v.Origin != nil && (inlinedHelper(v.Origin) || !v.Origin.Production && !v.Origin.Unknown && v.Origin.Total)
	}
	return false
}

// inlinedHelper reports a test helper whose checks and values are already part
// of the test. They are examined on their own, so the call adds nothing.
func inlinedHelper(op *graph.Operation) bool {
	return op.Summary != nil && !op.Production && !op.Unknown
}
