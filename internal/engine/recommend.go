package engine

import (
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// RejectingKindForWitness returns the weakest observation kind (from
// presence, type, cardinality, membership, relationship, equality) that is
// strictly stronger than currentKind and is proven to reject the specific
// reported witness against a grounded expected value from the test.
//
// If no grounded expected value is available, or if no check kind is proven to
// reject witness, it abstains by returning "". It never defaults to "equality".
func RejectingKindForWitness(expected, witness answer, currentKind string) string {
	if expected.Kind == "" || witness.Kind == "" {
		return ""
	}
	if expected.Kind == witness.Kind && expected.Raw == witness.Raw {
		// Candidate witness is identical to the expected value; no check rejects it.
		return ""
	}
	// 1. Presence: rejects when expected is non-empty/non-null and witness is empty/null.
	if currentKind == "" || currentKind == "execution" {
		if !isEmptyAnswer(expected) && isEmptyAnswer(witness) {
			return "presence"
		}
	}
	// 2. Type: rejects when expected and witness have distinct modeled kinds.
	if expected.Kind != witness.Kind {
		return "type"
	}
	// 3. Sequence / collection semantics (element-level replay).
	if expElems, okE := parseSequenceElements(expected); okE {
		if witElems, okW := parseSequenceElements(witness); okW {
			// Cardinality rejects only when lengths actually differ.
			if len(expElems) != len(witElems) && currentKind != "cardinality" {
				return "cardinality"
			}
			// Membership rejects only when an expected element is absent from witness.
			// A reversal preserves membership, so membership does not reject it.
			if missingExpectedElement(expElems, witElems) && currentKind != "membership" {
				return "membership"
			}
			// Ordering (relationship) rejects when same multiset/elements appear in a different order.
			if len(expElems) == len(witElems) && !sameSequenceOrder(expElems, witElems) {
				return "relationship"
			}
		}
	}
	// 4. Text semantics.
	if expected.Kind == "text" && witness.Kind == "text" {
		if len(expected.Raw) != len(witness.Raw) && currentKind != "cardinality" && currentKind != "membership" && currentKind != "equality" {
			return "cardinality"
		}
		if expected.Raw != "" && !strings.Contains(witness.Raw, expected.Raw) && currentKind != "membership" && currentKind != "equality" {
			return "membership"
		}
		if expected.Raw != witness.Raw {
			return "equality"
		}
		return ""
	}
	// 5. General grounded equality: only when expected and witness are proven distinct.
	if expected.Raw != witness.Raw {
		return "equality"
	}
	return ""
}

func isEmptyAnswer(a answer) bool {
	switch a.Kind {
	case "null", "none":
		return true
	case "text":
		return a.Raw == "" || a.Raw == `""`
	case "collection":
		s := strings.TrimSpace(a.Raw)
		return s == "[]" || s == "{}" || s == "()"
	case "number":
		return a.Raw == "0"
	case "boolean":
		return a.Raw == "false"
	}
	return false
}

func parseSequenceElements(a answer) ([]string, bool) {
	if a.Kind != "collection" {
		return nil, false
	}
	s := strings.TrimSpace(a.Raw)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return []string{}, true
	}
	parts := strings.Split(inner, ",")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out, true
}

func missingExpectedElement(expected, witness []string) bool {
	present := make(map[string]bool, len(witness))
	for _, w := range witness {
		present[w] = true
	}
	for _, e := range expected {
		if !present[e] {
			return true
		}
	}
	return false
}

func sameSequenceOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// groundedExpectedForObservation extracts a concrete expected value already
// named by the test for o.result (from literal check operands or literal inputs).
// Returns (answer{}, false) when no grounded expected value exists.
func groundedExpectedForObservation(o *observation) (answer, bool) {
	if o == nil {
		return answer{}, false
	}
	for _, c := range o.checks {
		if len(c.Operands) < 2 {
			continue
		}
		if x, ok := literal(c.Operands[1]); ok {
			// A cardinality check operand (e.g. len(x) == 2) is a length, not an element value.
			if observationKind(c) == "cardinality" {
				continue
			}
			return x, true
		}
	}
	if o.result != nil {
		for _, arg := range o.result.Args {
			if x, ok := literal(arg); ok {
				return x, true
			}
		}
	}
	return answer{}, false
}

func strongestObservedKind(checks []*graph.Check) string {
	rank := map[string]int{
		"execution":    1,
		"presence":     2,
		"type":         3,
		"cardinality":  4,
		"membership":   5,
		"projection":   6,
		"relationship": 7,
		"equality":     8,
		"effect":       9,
	}
	best := ""
	for _, c := range checks {
		k := observationKind(c)
		if rank[k] > rank[best] {
			best = k
		}
	}
	return best
}

// rejectingKindForObservation computes the weakest observation kind proven to
// reject a specific admitted witness against a grounded expected value named in
// the test. Returns Unknown when an unknown reaches the result, and False when
// no grounded expected value or rejecting check kind can be proved.
func (a *arena) rejectingKindForObservation(o *observation) (string, query.Truth) {
	if o == nil || o.result == nil || o.test == nil {
		return "", query.Unknown
	}
	if a.isolatedResult(o) != query.True {
		return "", query.Unknown
	}
	expected, ok := groundedExpectedForObservation(o)
	if !ok {
		return "", query.False
	}
	currentKind := strongestObservedKind(o.checks)
	for _, mode := range []string{"reversed", "duplicate", "zero_size", "membership", "empty", "constant", "argument", "identity", "success"} {
		if wit, ok := a.observe(o, mode); ok {
			if rej := RejectingKindForWitness(expected, wit, currentKind); rej != "" {
				return rej, query.True
			}
		}
	}
	return "", query.False
}

// rejectingKindForObservationWitness proves a rejecting check kind for a
// specific reported witness on o, abstaining ("") when no grounded expected
// value exists or when the candidate check still passes the witness.
func rejectingKindForObservationWitness(o *observation, witness answer) string {
	if o == nil || o.result == nil || o.result.Unknown || o.result.Killed {
		return ""
	}
	expected, ok := groundedExpectedForObservation(o)
	if !ok {
		return ""
	}
	return RejectingKindForWitness(expected, witness, strongestObservedKind(o.checks))
}

// rejectingKindForConstraintObservation proves a rejecting check kind for a
// validated constraint-observation alternative against a grounded expected value
// named by the test. Abstains ("") when uncertain or ungrounded.
func rejectingKindForConstraintObservation(v *constraintObservation, alt string) string {
	if v == nil || v.uncertain || alt == "" {
		return ""
	}
	if v.expected == nil {
		return ""
	}
	expected, ok := literal(v.expected)
	if !ok {
		return ""
	}
	witKind := "text"
	if strings.HasPrefix(alt, "[") && strings.HasSuffix(alt, "]") {
		witKind = "collection"
	} else if alt == "0" {
		witKind = "number"
	} else if alt == "false" {
		witKind = "boolean"
	}
	return RejectingKindForWitness(expected, answer{Kind: witKind, Raw: alt}, v.kind)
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
	// and has a validated witness + proven rejecting check kind, enrich it with a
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
		// Abstain from naming a specific check kind when unproved.
		checkKind = "value"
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
