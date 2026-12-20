package engine

import (
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// rejectingKindForObservation computes the weakest observation kind that would
// reject a witness admitted by the modeled checks on o. Returns Unknown when an
// unknown reaches the result or checks are not closed.
func (a *arena) rejectingKindForObservation(o *observation) (string, query.Truth) {
	if o == nil || o.result == nil || o.test == nil {
		return "", query.Unknown
	}
	if a.isolatedResult(o) != query.True {
		return "", query.Unknown
	}
	// Check replay substitutions in order of specificity to determine the weakest
	// observation kind that rejects an admitted wrong answer.
	if _, ok := a.observe(o, "reversed"); ok {
		return "relationship", query.True
	}
	if _, ok := a.observe(o, "duplicate"); ok {
		return "cardinality", query.True
	}
	if _, ok := a.observe(o, "zero_size"); ok {
		return "cardinality", query.True
	}
	if _, ok := a.observe(o, "membership"); ok {
		return "equality", query.True
	}
	for _, mode := range []string{"empty", "constant", "argument", "identity", "success"} {
		if _, ok := a.observe(o, mode); ok {
			return strongestRejectionKind(o.checks), query.True
		}
	}
	return "", query.False
}

func strongestRejectionKind(checks []*graph.Check) string {
	hasPresence, hasType, hasCardinality, hasMembership := false, false, false, false
	for _, c := range checks {
		switch observationKind(c) {
		case "presence":
			hasPresence = true
		case "type":
			hasType = true
		case "cardinality":
			hasCardinality = true
		case "membership":
			hasMembership = true
		}
	}
	switch {
	case hasMembership:
		return "equality"
	case hasCardinality:
		return "membership"
	case hasType, hasPresence:
		return "equality"
	default:
		return "equality"
	}
}

func rejectingKindForConstraintObservation(v *constraintObservation) string {
	if v == nil || v.uncertain {
		return ""
	}
	switch v.kind {
	case "cardinality", "length", "size":
		return "membership"
	case "type", "presence", "present":
		return "equality"
	case "membership":
		return "equality"
	case "execution":
		return "equality"
	default:
		return ""
	}
}

func rejectingKindForSubstitution(mode string, o *observation) string {
	if o != nil && o.result != nil && (o.result.Unknown || o.result.Killed) {
		return ""
	}
	switch mode {
	case "reversed":
		return "relationship"
	case "duplicate", "zero_size":
		return "cardinality"
	case "membership", "identity", "constant", "argument", "empty", "success":
		return "equality"
	default:
		return ""
	}
}

// populateRecommendation renders finding-specific advice from the rule's
// template/variants and the finding's validated witness and cause.
func populateRecommendation(f *Finding) {
	if f == nil {
		return
	}
	if f.Rule.Claim == "admits" && f.Witness != nil && f.Witness.RejectingKind != "" {
		f.RecommendedCheck = f.Witness.RejectingKind
	}

	tmpl, variant := selectAdviceTemplate(f)
	f.AdviceVariant = variant
	rendered := renderAdviceTemplate(tmpl, f)

	// When an admits rule uses a plain static sentence (no template placeholders)
	// and has a validated witness + rejecting check kind, enrich it with a
	// conditional contract-first recommendation.
	if f.Rule.Claim == "admits" && !strings.Contains(tmpl, "{") && f.Witness != nil && f.Witness.ValidatedValue != "" && f.RecommendedCheck != "" {
		base := strings.TrimSpace(rendered)
		val := f.Witness.ValidatedValue
		if strings.HasPrefix(strings.ToLower(base), "if ") {
			f.Recommendation = fmt.Sprintf("%s A %s check would reject %s.", base, f.RecommendedCheck, val)
			return
		}
		f.Recommendation = fmt.Sprintf("If this property is part of the contract, add a %s check that rejects %s. %s", f.RecommendedCheck, val, base)
		return
	}
	f.Recommendation = strings.TrimSpace(rendered)
}

func selectAdviceTemplate(f *Finding) (string, string) {
	if len(f.Rule.AdviceVariants) > 0 && f.Witness != nil {
		if f.Witness.Cause != "" {
			if tmpl, ok := f.Rule.AdviceVariants[f.Witness.Cause]; ok {
				return tmpl, f.Witness.Cause
			}
		}
		if f.Rule.Claim == "admits" && f.Witness.ValidatedValue == "" {
			if tmpl, ok := f.Rule.AdviceVariants["no_witness"]; ok {
				return tmpl, "no_witness"
			}
		}
	}
	return f.Rule.Advice, "default"
}

func renderAdviceTemplate(tmpl string, f *Finding) string {
	if !strings.Contains(tmpl, "{") {
		return tmpl
	}
	var cause, witnessVal, callName, secondSite, checkKind string
	if f.Witness != nil {
		cause = f.Witness.Value
		witnessVal = f.Witness.ValidatedValue
		if witnessVal == "" {
			witnessVal = f.Witness.Value
		}
		callName = f.Witness.CallName
		secondSite = f.Witness.SecondSite
	}
	checkKind = f.RecommendedCheck
	if checkKind == "" {
		checkKind = "stronger"
	}
	if callName == "" {
		callName = "the call"
	}
	spanText := ""
	if f.Span.Path != "" {
		spanText = fmt.Sprintf("%s:%d", f.Span.Path, f.Span.Line)
	}
	r := strings.NewReplacer(
		"{cause}", cause,
		"{witness}", witnessVal,
		"{evidence}", f.Evidence,
		"{call}", callName,
		"{second_site}", secondSite,
		"{check_kind}", checkKind,
		"{span}", spanText,
	)
	return r.Replace(tmpl)
}

// GroupClaimRank returns 0 if any finding in g is cannot_fail, 1 otherwise.
func GroupClaimRank(g *Group) int {
	for _, f := range g.Findings {
		if f.Rule.Claim == "cannot_fail" {
			return 0
		}
	}
	return 1
}
