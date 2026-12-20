package engine

import (
	"fmt"
	"strings"
)

// populateRecommendation renders finding-specific advice and, for admits claims
// with a concrete witness, names the check kind that rejects the witness.
func populateRecommendation(f *Finding) {
	if f == nil {
		return
	}
	if f.Rule.Claim == "admits" && f.Witness != nil {
		f.RecommendedCheck = recommendedCheckKind(f.Witness)
	}
	base := strings.TrimSpace(f.Rule.Advice)
	if f.RecommendedCheck != "" && f.Witness != nil && f.Witness.Value != "" {
		f.Recommendation = fmt.Sprintf("Add a %s check that rejects %q. %s", f.RecommendedCheck, f.Witness.Value, base)
		return
	}
	if f.Witness != nil && f.Witness.Value != "" && f.Witness.Type == "source_span" {
		f.Recommendation = fmt.Sprintf("Narrow or remove %s. %s", f.Witness.Value, base)
		return
	}
	f.Recommendation = base
}

func recommendedCheckKind(w *Witness) string {
	if w == nil {
		return ""
	}
	switch w.Type {
	case "effect_trace":
		return "effect"
	case "feasible_path":
		return "path"
	case "case_matrix":
		return "case"
	case "typed_value", "observation_trace", "paired_slice", "revision_pair":
		v := strings.ToLower(w.Value)
		switch {
		case strings.Contains(v, "empty") || strings.Contains(v, "[]") || strings.Contains(v, "zero"):
			return "cardinality or equality"
		case strings.Contains(v, "revers") || strings.Contains(v, "swap"):
			return "order"
		case strings.Contains(v, "duplicat"):
			return "cardinality"
		case strings.Contains(v, "member") || strings.Contains(v, "omit"):
			return "membership"
		default:
			return "equality"
		}
	}
	return ""
}

// groupClaimRank returns 0 if any finding in g is cannot_fail, 1 otherwise.
func groupClaimRank(g *Group) int {
	for _, f := range g.Findings {
		if f.Rule.Claim == "cannot_fail" {
			return 0
		}
	}
	return 1
}
