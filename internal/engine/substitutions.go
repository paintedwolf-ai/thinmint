package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func omitWrite(t *graph.Test, op *graph.Operation) (answer, bool) {
	if !jointPath(t) || op.Unknown || len(op.Effects) != 1 || len(op.Results) != 1 || len(t.Operations) != 1 {
		return answer{}, false
	}
	effect := op.Effects[0]
	if effect.Kind != "write" || effect.Escapes || effect.Subject == nil || op.Summary == nil || !op.Summary.Complete {
		return answer{}, false
	}
	x, ok := literal(op.Returned)
	if !ok {
		return answer{}, false
	}
	d, ok := requirements(t)
	if !ok || d.subject != op.Results[0] || d.replay(x) != query.True {
		return answer{}, false
	}
	return answer{"omitted write", fmt.Sprintf("omit write at line %d and return %s %q", effect.Line, x.Kind, x.Raw)}, true
}
