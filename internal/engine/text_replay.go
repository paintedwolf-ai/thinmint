package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

// Text candidates are derived from concrete literals only. No string from
// the target is evaluated as a regular expression or interpolated template.
func textReplacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	if v == nil || v.Unknown || v.Killed || v.Origin == nil || v.Type != "" && v.Type != "text" || len(t.Checks) > 256 || !jointPath(t) {
		return answer{}, false
	}
	o := &observation{test: t, result: v}
	a := newArena()
	if a.isolatedResult(o) != query.True {
		return answer{}, false
	}
	var checks []constraint
	var parts []string
	size := 0
	for _, c := range t.Checks {
		if len(c.Operands) == 0 || !graph.SameView(c.Operands[0], v) {
			continue
		}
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
	if len(checks) == 0 {
		return answer{}, false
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
	case "identity", "first_only":
		if len(v.Origin.Arguments) != 1 {
			return answer{}, false
		}
		for _, arg := range v.Origin.Arguments {
			s, ok := graph.TextArgument(arg)
			if !ok || s == "" || arg.Unknown {
				continue
			}
			if mode == "first_only" {
				first, _, split := strings.Cut(s, "\n")
				if !split || first == "" || len(first)+1 == len(s) {
					continue
				}
				s = first
			}
			if x, ok := replay(s); ok {
				return x, true
			}
		}
	case "empty":
		return replay("")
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
