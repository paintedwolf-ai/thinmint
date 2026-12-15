package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Text candidates are derived from concrete literals only. No string from
// the target is evaluated as a regular expression or interpolated template.
func textReplacement(o *observation, mode string) (answer, bool) {
	v := o.result
	if v == nil || v.Unknown || v.Killed || v.Origin == nil || v.Type != "" && v.Type != "text" {
		return answer{}, false
	}
	var checks []constraint
	var parts []string
	size := 0
	for _, c := range o.checks {
		_, p, ok := lower(c)
		if !ok {
			return answer{}, false
		}
		if p.op == "contains" && p.want.Kind == "text" && p.want.Raw != "" {
			size += len(p.want.Raw) + 1
			if size > 2048 {
				return answer{}, false
			}
			parts = append(parts, p.want.Raw)
		}
		checks = append(checks, p)
	}
	replay := func(s string) (answer, bool) {
		x := answer{"text", s}
		if len(s) > 4096 {
			return answer{}, false
		}
		for _, p := range checks {
			if p.eval(x) != query.True {
				return answer{}, false
			}
		}
		return x, true
	}
	switch mode {
	case "identity":
		if len(v.Origin.Arguments) == 1 {
			arg := v.Origin.Arguments[0]
			if s, ok := graph.TextArgument(arg); ok && s != "" && !arg.Unknown {
				return replay(s)
			}
		}
	case "duplicate", "reversed":
		if len(parts) < 2 || parts[0] == parts[len(parts)-1] {
			return answer{}, false
		}
		initial := strings.Join(parts, "\n")
		if _, ok := replay(initial); !ok {
			return answer{}, false
		}
		if mode == "duplicate" {
			parts = append(parts, parts...)
		} else {
			for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
				parts[i], parts[j] = parts[j], parts[i]
			}
		}
		changed := strings.Join(parts, "\n")
		if changed == initial {
			return answer{}, false
		}
		x, ok := replay(changed)
		if !ok || v.Type != "" {
			return x, ok
		}
		// Untyped membership also admits element comparisons. Require
		// both interpretations and retain both examples for review.
		encoded, err := json.Marshal(parts)
		candidate := answer{"collection", string(encoded)}
		if err != nil || (domain{kind: "collection", checks: checks}).replay(candidate) != query.True {
			return answer{}, false
		}
		value := fmt.Sprintf("text %q or sequence %s", changed, encoded)
		return answer{"membership", value}, len(value) <= 4096
	}
	return answer{}, false
}
