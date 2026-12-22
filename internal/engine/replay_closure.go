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

// replayGapFor looks for an operation on subject that could reject a candidate
// and that is not part of a check. A witness is validated only without one.
// The checks themselves are evaluated by replay.
func replayGapFor(a *arena, t *graph.Test, subject *graph.Value) (replayGap, bool) {
	checked := map[*graph.Value]bool{}
	for _, c := range t.Checks {
		for _, v := range c.Operands {
			checked[v] = true
		}
	}
	for _, v := range t.Values {
		if v == subject || checked[v] || acceptsAnyInput(v) || a.depends(v, subject) != query.True {
			continue
		}
		return replayGap{v.Span, "an operation on the result that could fail"}, true
	}
	for _, op := range t.Operations {
		if len(op.Results) > 0 || inlinedHelper(op) {
			continue
		}
		for _, arg := range op.Arguments {
			if a.depends(arg, subject) == query.True {
				return replayGap{op.Span, "an effect that receives the result"}, true
			}
		}
	}
	return replayGap{}, false
}

// acceptsAnyInput lists the derived values that every candidate can produce
// without failing. Their own consumers are examined separately.
func acceptsAnyInput(v *graph.Value) bool {
	if v.Unknown {
		return false
	}
	switch v.Kind {
	case "id", "slot", "element", "collection", "pair", "text":
		return true
	case "expression":
		switch v.Name {
		case "interpolate", "==", "!=", "===", "!==", "is", "is not", "not", "!", "&":
			return true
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
