package engine

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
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
		return ""
	}
	// 1. Presence: rejects only when expected is non-absent and witness is absent (null/none).
	// Never treat numeric 0 or boolean false as absent.
	if currentKind == "" || currentKind == "execution" {
		if !isAbsentAnswer(expected) && isAbsentAnswer(witness) {
			return "presence"
		}
	}
	// 2. Type: rejects when expected and witness have distinct modeled kinds.
	if expected.Kind != witness.Kind {
		if currentKind != "type" {
			return "type"
		}
		return ""
	}
	// 3. Collection semantics using JSON-decoded structured elements (never raw comma splitting).
	if expected.Kind == "collection" && witness.Kind == "collection" {
		expElems, okE := decodeCollectionElements(expected.Raw)
		witElems, okW := decodeCollectionElements(witness.Raw)
		if !okE || !okW {
			return ""
		}
		// Cardinality rejects only when lengths actually differ.
		if len(expElems) != len(witElems) && currentKind != "cardinality" {
			return "cardinality"
		}
		// Membership rejects only when an expected element is absent from witness.
		// A reversal preserves membership, so membership does not reject it.
		if missingExpectedElement(expElems, witElems) && currentKind != "membership" {
			return "membership"
		}
		// Ordering (relationship) rejects when same length and elements appear in a different order.
		if len(expElems) == len(witElems) && !sameSequenceOrder(expElems, witElems) {
			return "relationship"
		}
		// Decoded elements match in length and order (structurally equal despite
		// raw whitespace or numeric spelling differences like [1,2] vs [1, 2]).
		return ""
	}
	// 4. Text semantics (ASCII length only, matching constraints.go).
	if expected.Kind == "text" && witness.Kind == "text" {
		if graph.IsASCII(expected.Raw) && graph.IsASCII(witness.Raw) && len(expected.Raw) != len(witness.Raw) &&
			currentKind != "cardinality" && currentKind != "membership" && currentKind != "equality" {
			return "cardinality"
		}
		if expected.Raw != "" && !strings.Contains(witness.Raw, expected.Raw) &&
			currentKind != "membership" && currentKind != "equality" {
			return "membership"
		}
		if expected.Raw != witness.Raw && currentKind != "equality" {
			return "equality"
		}
		return ""
	}
	// 5. Grounded scalar equality using typed/numeric equivalence (never raw whitespace).
	if expected.Kind == "number" && witness.Kind == "number" && currentKind != "equality" {
		eq, ok := numbersEqual(expected.Raw, witness.Raw)
		if !ok || eq {
			return ""
		}
		return "equality"
	}
	if expected.Kind == "bool" && witness.Kind == "bool" && currentKind != "equality" {
		if strings.EqualFold(strings.TrimSpace(expected.Raw), strings.TrimSpace(witness.Raw)) {
			return ""
		}
		return "equality"
	}
	return ""
}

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

func isAbsentAnswer(a answer) bool {
	return a.Kind == "null" || a.Kind == "none"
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

// literalValue converts a typed *graph.Value (scalar or collection literal of
// literal elements) into a typed answer without inspecting display text.
func literalValue(v *graph.Value) (answer, bool) {
	if v == nil || v.Unknown {
		return answer{}, false
	}
	if x, ok := literal(v); ok {
		return x, true
	}
	if v.Kind == "collection" {
		elems := make([]any, 0, len(v.Args))
		for _, arg := range v.Args {
			x, ok := literal(arg)
			if !ok {
				return answer{}, false
			}
			switch x.Kind {
			case "text":
				elems = append(elems, x.Raw)
			case "number":
				elems = append(elems, x.int())
			case "bool":
				elems = append(elems, x.Raw == "true")
			default:
				return answer{}, false
			}
		}
		data, err := json.Marshal(elems)
		if err != nil {
			return answer{}, false
		}
		return answer{Kind: "collection", Raw: string(data)}, true
	}
	return answer{}, false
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

func testPatchesTarget(t *graph.Test, target string) bool {
	if t == nil || target == "" {
		return false
	}
	for _, op := range t.Operations {
		if op == nil {
			continue
		}
		if op.Setup || op.ConfiguredReturn {
			if op.Target == target {
				return true
			}
		}
		if r := op.Replacement; r != nil && slices.ContainsFunc(slices.Concat(r.Answered, r.Possible), func(o *graph.Operation) bool { return o.Target == target }) {
			return true
		}
	}
	return false
}

// pureResolvedCall verifies that op has a resolved definition identity,
// positive purity/completeness proof (op.Pure && op.Total, or a complete
// effect-free summary), a non-unknown result, and literal arguments.
func pureResolvedCall(op *graph.Operation) bool {
	if op == nil || op.Unknown || op.Target == "" || len(op.Results) != 1 || op.Setup || op.ConfiguredReturn {
		return false
	}
	pure := (op.Pure && op.Total) || (op.Summary != nil && op.Summary.Complete && effectFree(op) == query.True)
	if !pure {
		return false
	}
	if op.Results[0] == nil || op.Results[0].Unknown {
		return false
	}
	for _, arg := range op.Arguments {
		if _, ok := literalValue(arg); !ok {
			return false
		}
	}
	return true
}

// groundedExpectedForOperation searches sibling tests in the same file for
// whole-result equality checks on the exact same resolved target definition
// (op.Target, never bare name spelling), with equivalent supported inputs and
// compatible pure/total non-double context. Scans ALL matching siblings and
// abstains when any two siblings disagree on the expected value.
func groundedExpectedForOperation(fileTests []*graph.Test, curTest *graph.Test, op *graph.Operation) (answer, graph.Span, bool) {
	if !pureResolvedCall(op) {
		return answer{}, graph.Span{}, false
	}
	if curTest == nil {
		for _, s := range fileTests {
			if s != nil && slices.Contains(s.Operations, op) {
				curTest = s
				break
			}
		}
	}
	if testPatchesTarget(curTest, op.Target) {
		return answer{}, graph.Span{}, false
	}
	var found answer
	var foundSpan graph.Span
	matched := false
	for _, s := range fileTests {
		if s == nil || s == curTest || s.Skipped || slices.Contains(s.Operations, op) {
			continue
		}
		if testPatchesTarget(s, op.Target) {
			continue
		}
		for _, c := range s.Checks {
			if c == nil || c.Kind == "inert" || s.IsIdle(c) || c.Kind != "equal" || len(c.Operands) < 2 {
				continue
			}
			if inExpectedFailureScope(s, c) {
				continue
			}
			subj := c.Operands[0]
			if subj == nil || subj.Origin == nil || graph.SizeOf(subj) != nil {
				continue
			}
			sop := subj.Origin
			if !pureResolvedCall(sop) {
				continue
			}
			if sop.Target != op.Target || equalInputs(op, sop) != query.True {
				continue
			}
			x, ok := literalValue(c.Operands[1])
			if !ok {
				continue
			}
			if !matched {
				found = x
				foundSpan = c.Span
				matched = true
			} else if !answersEqual(found, x) {
				// Conflicting sibling expectations: abstain regardless of order.
				return answer{}, graph.Span{}, false
			}
		}
	}
	if !matched {
		return answer{}, graph.Span{}, false
	}
	return found, foundSpan, true
}

// inExpectedFailureScope reports whether c sits synchronously inside an
// expected_failure region, including through nested cleanup (try/finally)
// or handler (except/catch) blocks. Deferred cleanups registered on the test
// body are parented under body rather than expected_failure.
func inExpectedFailureScope(s *graph.Test, c *graph.Check) bool {
	for _, reg := range s.Regions {
		if !slices.Contains(reg.Checks, c) {
			continue
		}
		for cur := reg; cur != nil; cur = cur.Parent {
			if cur.Kind == "expected_failure" {
				return true
			}
		}
	}
	return false
}

// rejectingKindForConstraintObservation proves a rejecting check kind for a
// typed constraint-observation alternative against a grounded whole-result
// expected value (either from a direct whole-result equality check where
// v.kind == "equality", or from a consistent sibling case calling the exact
// same resolved target with equivalent inputs). Abstains ("") when uncertain,
// ungrounded, or conflicting.
func rejectingKindForConstraintObservation(fileTests []*graph.Test, v *constraintObservation, alt answer) (string, graph.Span) {
	if v == nil || v.uncertain || v.part.v != nil || alt.Kind == "" {
		return "", graph.Span{}
	}
	var expected answer
	var groundSpan graph.Span
	var ok bool
	if v.kind == "equality" && v.expected != nil {
		expected, ok = literalValue(v.expected)
	}
	if !ok && v.operation != nil {
		expected, groundSpan, ok = groundedExpectedForOperation(fileTests, nil, v.operation)
	}
	if !ok {
		return "", graph.Span{}
	}
	rej := RejectingKindForWitness(expected, alt, v.kind)
	if rej == "" {
		return "", graph.Span{}
	}
	return rej, groundSpan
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
