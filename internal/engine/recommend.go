package engine

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

func numbersEqual(a, b string) (bool, bool) {
	ra, okA := new(big.Rat).SetString(strings.TrimSpace(a))
	rb, okB := new(big.Rat).SetString(strings.TrimSpace(b))
	if !okA || !okB {
		return false, false
	}
	return ra.Cmp(rb) == 0, true
}

func canonicalJSONValue(v any) (string, bool) {
	switch x := v.(type) {
	case json.Number:
		r, ok := new(big.Rat).SetString(strings.TrimSpace(x.String()))
		if !ok {
			return "", false
		}
		return "num:" + r.RatString(), true
	case string:
		b, err := json.Marshal(x)
		if err != nil {
			return "", false
		}
		return "str:" + string(b), true
	case bool:
		if x {
			return "bool:true", true
		}
		return "bool:false", true
	case nil:
		return "null", true
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return "", false
		}
		return "raw:" + string(b), true
	}
}

// decodeCollectionElements parses a JSON-encoded collection answer into
// exact canonical element keys (preserving arbitrary-precision integer/rational
// equality without float64 precision loss or raw comma splitting).
func decodeCollectionElements(raw string) ([]string, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var elems []any
	if err := dec.Decode(&elems); err != nil {
		return nil, false
	}
	out := make([]string, len(elems))
	for i, e := range elems {
		key, ok := canonicalJSONValue(e)
		if !ok {
			return nil, false
		}
		out[i] = key
	}
	return out, true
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

func answersEqual(a, b answer) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case "collection":
		ae, okA := decodeCollectionElements(a.Raw)
		be, okB := decodeCollectionElements(b.Raw)
		return okA && okB && sameSequenceOrder(ae, be)
	case "number":
		eq, ok := numbersEqual(a.Raw, b.Raw)
		return ok && eq
	case "bool":
		return strings.EqualFold(strings.TrimSpace(a.Raw), strings.TrimSpace(b.Raw))
	default:
		return a.Raw == b.Raw
	}
}

// Example returns the display value and whether it is one validated alternative.
// A validated empty string is a concrete alternative.
func (w *Witness) Example() (string, bool) {
	if w == nil {
		return "", false
	}
	if w.Type == "observation_pair" {
		return w.Value, false
	}
	if w.Validated || w.ValidatedValue != "" {
		if w.Type == "text" || w.traceText || w.ValidatedValue == "" {
			return strconv.Quote(w.ValidatedValue), true
		}
		return w.ValidatedValue, true
	}
	return w.Value, false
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
	val, validated := f.Witness.Example()
	if f.Rule.Claim == "admits" && !strings.Contains(tmpl, "{") && validated && f.RecommendedCheck != "" {
		base := strings.TrimSpace(rendered)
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
		if _, validated := f.Witness.Example(); f.Rule.Claim == "admits" && !validated {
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
		witnessVal, _ = f.Witness.Example()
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
