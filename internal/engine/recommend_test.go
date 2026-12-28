package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRecommendationsVariantsAndRejectingKind(t *testing.T) {
	// RM02 + RM03 positive: T703-style admits template with validated witness and rejecting kind.
	fAdmits := Finding{
		ID: "id-admits",
		Rule: query.Rule{
			ID:     "R_SHAPE",
			Claim:  "admits",
			Advice: "If the contents are part of the contract, add a {check_kind} check that rejects {witness}.",
			AdviceVariants: map[string]string{
				"no_witness": "If the contract includes content, check a value or element property (no concrete counterexample could be built).",
			},
		},
		Witness: &Witness{
			Type:           "observation_trace",
			Value:          `cardinality, independent expectation = true; alternative ["", ""]`,
			ValidatedValue: `["", ""]`,
			Cause:          "cardinality",
			RejectingKind:  "membership",
		},
	}
	populateRecommendation(&fAdmits)
	if fAdmits.RecommendedCheck != "membership" {
		t.Fatalf("expected RecommendedCheck=membership, got %q", fAdmits.RecommendedCheck)
	}
	if fAdmits.AdviceVariant != "default" {
		t.Fatalf("expected default variant, got %q", fAdmits.AdviceVariant)
	}
	if !strings.HasPrefix(fAdmits.Recommendation, "If ") || !strings.Contains(fAdmits.Recommendation, `["", ""]`) || !strings.Contains(fAdmits.Recommendation, "membership") {
		t.Fatalf("unexpected admits recommendation: %q", fAdmits.Recommendation)
	}

	// RM02 + RM03 countercase: unvalidated witness selects no_witness variant and withholds RecommendedCheck.
	fNoWitness := Finding{
		ID:   "id-nowitness",
		Rule: fAdmits.Rule,
		Witness: &Witness{
			Type:      "observation_trace",
			Value:     "cardinality; unvalidated",
			Validated: false,
		},
	}
	populateRecommendation(&fNoWitness)
	if fNoWitness.RecommendedCheck != "" {
		t.Fatalf("expected empty RecommendedCheck when no witness validated, got %q", fNoWitness.RecommendedCheck)
	}
	if fNoWitness.AdviceVariant != "no_witness" {
		t.Fatalf("expected no_witness variant, got %q", fNoWitness.AdviceVariant)
	}

	// RM02 positive: validated empty-string text witness ("") MUST select the
	// validated template (NOT no_witness) and render "" cleanly.
	fEmptyText := Finding{
		ID:   "id-empty-text",
		Rule: fAdmits.Rule,
		Witness: &Witness{
			Type:           "observation_trace",
			Value:          `presence, independent expectation = true; alternative `,
			Validated:      true,
			ValidatedValue: "",
			Cause:          "presence",
			RejectingKind:  "equality",
		},
	}
	populateRecommendation(&fEmptyText)
	if fEmptyText.AdviceVariant != "default" {
		t.Fatalf("validated empty-string witness must not fall back to no_witness, got variant=%q", fEmptyText.AdviceVariant)
	}
	if !strings.Contains(fEmptyText.Recommendation, `""`) || !strings.Contains(fEmptyText.Recommendation, "equality") {
		t.Fatalf("expected validated empty-string witness rendered as \"\" with equality, got %q", fEmptyText.Recommendation)
	}

	// The selected variant interpolates the call name.
	constRule := query.Rule{
		ID:     "R_CONST",
		Claim:  "cannot_fail",
		Gate:   true,
		Advice: "Replace the constant condition with a check on the computed result.",
		AdviceVariants: map[string]string{
			"async_handle": "Check the outcome of {call}.",
		},
	}
	fAwait := Finding{
		ID:      "id-await",
		Rule:    constRule,
		Witness: &Witness{Type: "source_span", Cause: "async_handle", CallName: "fetch_total", Value: "coroutine handle"},
	}
	populateRecommendation(&fAwait)
	if fAwait.AdviceVariant != "async_handle" || !strings.Contains(fAwait.Recommendation, "fetch_total") {
		t.Fatalf("expected async_handle variant with call name, got variant=%q rec=%q", fAwait.AdviceVariant, fAwait.Recommendation)
	}
}

func TestAcknowledgementSources(t *testing.T) {
	t.Parallel()
	yaml := query.Source{Name: "team.yaml", Data: []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: first\n    reason: reviewed\n")}
	decode := func(entry string) (map[string]string, error) {
		doc := `{"schema":"thinmint.ack/v1","acknowledged":[{
` + entry + `}]}`
		return DecodeAcknowledgements([]query.Source{yaml, {Name: "local.json", Data: []byte(doc)}})
	}
	got, err := decode(`"id": "second", "reason": " scoped "`)
	if err != nil || len(got) != 2 || got["first"] != "reviewed" || got["second"] != "scoped" {
		t.Fatalf("mixed sources: %v, %v", got, err)
	}
	for _, tc := range []struct {
		entry     string
		line, col int
	}{
		{`"id": "first", "reason": "scoped"`, 2, 7},
		{`"id": "second",
"id": "other", "reason": "scoped"`, 3, 7},
		{`"reason": false, "id": "second"`, 2, 11},
		{`"reason": `, 2, 11},
	} {
		got, err := decode(tc.entry)
		want := docload.Span{File: "local.json", Line: tc.line, Column: tc.col}
		if issue, ok := err.(docload.Error); !ok || issue.Span != want || got != nil {
			t.Errorf("%q: want rejection at %+v, got %v, %v", tc.entry, want, got, err)
		}
	}
}

func TestAcknowledgementsAndGateSemantics(t *testing.T) {
	fGated := Finding{
		ID:   "id-gated",
		Rule: query.Rule{ID: "R_GATE", Claim: "cannot_fail", Gate: true, Severity: "medium", Advice: "Fix it."},
	}
	fUngatedCertain := Finding{
		ID:   "id-ungated",
		Rule: query.Rule{ID: "R_NOGATE", Claim: "cannot_fail", Gate: false, Severity: "high", Advice: "Fix it."},
	}
	fAdmits := Finding{
		ID:   "id-admits",
		Rule: query.Rule{ID: "R_ADMITS", Claim: "admits", Gate: false, Severity: "medium", Advice: "Check contents."},
	}

	rep := &Report{
		baseFindingIDs: map[string]bool{"id-preexisting": true},
		Groups: []*Group{
			{ID: "g1", Test: "TestGated", Findings: []Finding{fGated}},
			{ID: "g2", Test: "TestUngated", Findings: []Finding{fUngatedCertain}},
			{ID: "g3", Test: "TestAdmits", Findings: []Finding{fAdmits}},
		},
	}

	// Only rule with gate: true and claim: cannot_fail gates.
	if got := rep.GateFindings(false); len(got) != 1 || got[0].ID != "id-gated" {
		t.Fatalf("expected only id-gated to fail gate, got %+v", got)
	}

	// A finding that takes the meaning of a name for granted does not fail the gate.
	rep.Groups[0].Findings[0].Assumed = []graph.Assumption{{Reason: "no other import supplies the name", Name: "assertEquals"}}
	if got := rep.GateFindings(false); len(got) != 0 {
		t.Fatalf("expected a finding with an assumption not to fail the gate, got %+v", got)
	}
	rep.Groups[0].Findings[0].Assumed = nil

	// Pre-existing finding under --changed does not fail gate.
	rep.baseFindingIDs["id-gated"] = true
	if got := rep.GateFindings(true); len(got) != 0 {
		t.Fatalf("expected pre-existing finding not to fail --changed gate, got %+v", got)
	}
	delete(rep.baseFindingIDs, "id-gated")

	// Reject acknowledgement without reason.
	badAck := "schema: thinmint.ack/v1\nacknowledged:\n  - id: id-gated\n"
	if _, err := DecodeAcknowledgements([]query.Source{{Name: "bad.yaml", Data: []byte(badAck)}}); err == nil {
		t.Fatalf("expected missing reason to be rejected")
	}

	// Decode valid ack with one matched entry and one stale entry.
	ackYAML := "schema: thinmint.ack/v1\nacknowledged:\n  - id: id-gated\n    reason: Intentional smoke check\n  - id: id-stale\n    reason: Old finding\n"
	acks, err := DecodeAcknowledgements([]query.Source{{Name: "ack.yaml", Data: []byte(ackYAML)}})
	if err != nil {
		t.Fatal(err)
	}
	rep.ApplyAcknowledgements(acks, map[string]string{"id-stale": "Old finding"}, true)

	if rep.Run.Acknowledged != 1 || rep.Run.AcknowledgedCertain != 1 {
		t.Fatalf("expected 1 acknowledged (1 cannot_fail), got %d (%d)", rep.Run.Acknowledged, rep.Run.AcknowledgedCertain)
	}
	if len(rep.StaleAcknowledgements) != 1 || rep.StaleAcknowledgements[0].ID != "id-stale" {
		t.Fatalf("expected 1 stale acknowledgement (id-stale), got %+v", rep.StaleAcknowledgements)
	}
	if len(rep.AddedAcknowledgements) != 1 || rep.AddedAcknowledgements[0].ID != "id-gated" {
		t.Fatalf("expected 1 added acknowledgement (id-gated), got %+v", rep.AddedAcknowledgements)
	}
	if got := rep.GateFindings(false); len(got) != 0 {
		t.Fatalf("expected 0 gated findings after ack, got %+v", got)
	}
}

func TestRecommendedCheckIndependentOfWitnessProse(t *testing.T) {
	// Vary witness prose to contain misleading keywords ("reversed", "duplicate",
	// "empty", "member") while semantic RejectingKind is fixed or withheld.
	rule := query.Rule{
		ID:     "R_SEM",
		Claim:  "admits",
		Advice: "If contents matter, check them.",
	}
	fWithheld := Finding{
		ID:   "id-prose-1",
		Rule: rule,
		Witness: &Witness{
			Type:           "typed_value",
			Value:          "reversed duplicate empty [] member omit",
			ValidatedValue: "reversed duplicate empty [] member omit",
			RejectingKind:  "",
		},
	}
	populateRecommendation(&fWithheld)
	if fWithheld.RecommendedCheck != "" {
		t.Fatalf("expected withheld RecommendedCheck despite keywords in prose, got %q", fWithheld.RecommendedCheck)
	}

	fSemantic := Finding{
		ID:   "id-prose-2",
		Rule: rule,
		Witness: &Witness{
			Type:           "typed_value",
			Value:          "reversed duplicate empty []",
			ValidatedValue: "42",
			RejectingKind:  "membership",
		},
	}
	populateRecommendation(&fSemantic)
	if fSemantic.RecommendedCheck != "membership" {
		t.Fatalf("expected semantic RejectingKind=membership regardless of prose, got %q", fSemantic.RecommendedCheck)
	}
}

func TestCandidateSpecificRejectionProof(t *testing.T) {
	// Reversal preserves cardinality (2) and membership ({a, b}); only ordering rejects it.
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `["a", "b"]`},
		answer{Kind: "collection", Raw: `["b", "a"]`},
		"membership",
	); got != "relationship" {
		t.Fatalf("reversal must recommend relationship (ordering), got %q", got)
	}

	// Duplicate preserving cardinality (len 2 == len 2): cardinality still passes, membership rejects it.
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `["a", "b"]`},
		answer{Kind: "collection", Raw: `["a", "a"]`},
		"cardinality",
	); got != "membership" {
		t.Fatalf("same-length duplicate must recommend membership (not cardinality), got %q", got)
	}

	// Control (a): identical witness still passes every check -> must abstain.
	if got := RejectingKindForWitness(
		answer{Kind: "text", Raw: "ok"},
		answer{Kind: "text", Raw: "ok"},
		"presence",
	); got != "" {
		t.Fatalf("expected abstention when witness matches expected, got %q", got)
	}

	// Control (b): ungrounded expected value -> must abstain, never default to equality.
	if got := RejectingKindForWitness(
		answer{},
		answer{Kind: "collection", Raw: `["", ""]`},
		"cardinality",
	); got != "" {
		t.Fatalf("expected abstention when no grounded expected value exists, got %q", got)
	}

	// Control (c): comma inside a single element ["a,b"] has length 1, not 2.
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `["a,b"]`},
		answer{Kind: "collection", Raw: `["a", "b"]`},
		"presence",
	); got != "cardinality" {
		t.Fatalf(`["a,b"] (len 1) vs ["a","b"] (len 2) must prove cardinality, got %q`, got)
	}

	// Control (d): 0 and false are not absent; presence must NOT be suggested.
	if got := RejectingKindForWitness(
		answer{Kind: "number", Raw: "1"},
		answer{Kind: "number", Raw: "0"},
		"execution",
	); got != "equality" {
		t.Fatalf("expected equality (not presence) for 1 vs 0, got %q", got)
	}
	if got := RejectingKindForWitness(
		answer{Kind: "bool", Raw: "true"},
		answer{Kind: "bool", Raw: "false"},
		"execution",
	); got != "equality" {
		t.Fatalf("expected equality (not presence) for true vs false, got %q", got)
	}

	// Control (e): structurally equivalent collections ([1,2] vs [1, 2], [1] vs [1.0])
	// and equivalent numbers (1 vs 1.0) must abstain (""), never claim unequal.
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `[1,2]`},
		answer{Kind: "collection", Raw: `[1, 2]`},
		"presence",
	); got != "" {
		t.Fatalf("structurally equivalent [1,2] vs [1, 2] must abstain, got %q", got)
	}
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `[1]`},
		answer{Kind: "collection", Raw: `[1.0]`},
		"presence",
	); got != "" {
		t.Fatalf("numerically equivalent [1] vs [1.0] must abstain, got %q", got)
	}
	if got := RejectingKindForWitness(
		answer{Kind: "number", Raw: "1"},
		answer{Kind: "number", Raw: "1.0"},
		"presence",
	); got != "" {
		t.Fatalf("numerically equivalent 1 vs 1.0 must abstain, got %q", got)
	}

	// Control (f): adjacent int64 values beyond 2^53 must NOT be conflated.
	if got := RejectingKindForWitness(
		answer{Kind: "number", Raw: "9007199254740992"},
		answer{Kind: "number", Raw: "9007199254740993"},
		"presence",
	); got != "equality" {
		t.Fatalf("adjacent int64 beyond 2^53 must prove equality, got %q", got)
	}
	if got := RejectingKindForWitness(
		answer{Kind: "collection", Raw: `[9007199254740992]`},
		answer{Kind: "collection", Raw: `[9007199254740993]`},
		"cardinality",
	); got != "membership" {
		t.Fatalf("adjacent int64 beyond 2^53 inside collections must prove membership, got %q", got)
	}
}

func TestReplayAlternativeSoundness(t *testing.T) {
	makeSizeCheck := func(subj *graph.Value, kind string, n string) *graph.Check {
		sizeVal := &graph.Value{Span: graph.Span{Path: "test_a.py"}, Kind: "call", Name: "len", Cardinality: &graph.CardinalityInputs{Size: subj}, Args: []*graph.Value{subj}, Deps: []*graph.Value{subj}}
		numVal := &graph.Value{Span: graph.Span{Path: "test_a.py"}, Kind: "number", Raw: n, Type: "number"}
		return &graph.Check{Kind: kind, Operands: []*graph.Value{sizeVal, numVal}}
	}

	// 1. Strict bound len(x) > 3 vs len(x) == 3.
	subjEq := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	testEq := &graph.Test{Checks: []*graph.Check{makeSizeCheck(subjEq, "equal", "3")}}
	if got, ok := replayAlternativeForSubject(newArena(), testEq, subjEq); !ok || got.first.Kind != "collection" || got.first.Raw != `["", "", ""]` {
		t.Fatalf("len(x) == 3 expected 3-element collection, got %+v (ok=%v)", got, ok)
	}

	subjGt := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	testGt := &graph.Test{Checks: []*graph.Check{makeSizeCheck(subjGt, "gt", "3")}}
	if got, ok := replayAlternativeForSubject(newArena(), testGt, subjGt); !ok || got.first.Kind != "collection" || got.first.Raw != `["", "", "", ""]` {
		t.Fatalf("len(x) > 3 must NOT admit length 3; expected 4-element collection, got %+v (ok=%v)", got, ok)
	}

	// 2. Mixed content check: len(x) == 2 && x[0] == "a" -> MUST abstain.
	subjMixed := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	elem0 := &graph.Value{Kind: "index", Raw: "items[0]", Deps: []*graph.Value{subjMixed}}
	strA := &graph.Value{Kind: "text", Raw: `"a"`, Type: "text"}
	testMixed := &graph.Test{
		Values: []*graph.Value{subjMixed, elem0, strA},
		Checks: []*graph.Check{
			makeSizeCheck(subjMixed, "equal", "2"),
			{Kind: "equal", Operands: []*graph.Value{elem0, strA}},
		},
	}
	aMixed := newArena()
	aMixed.wrap(testMixed)
	if got, ok := replayAlternativeForSubject(aMixed, testMixed, subjMixed); ok {
		t.Fatalf("len(x)==2 && x[0]==\"a\" must abstain, got %+v", got)
	}

	// Paired flow control: an argument passed to an unresolved call without a
	// summarized return dependency must NOT establish a certain dependency in
	// flowClosure.depends (returns Unknown, while an unrelated value returns False).
	ignoredArg := &graph.Value{Kind: "call", Name: "secret", Type: "text"}
	unresolvedRet := &graph.Value{Kind: "call", Name: "constant_fn", Type: "number", Args: []*graph.Value{ignoredArg}, Origin: &graph.Operation{Unknown: true}}
	unrelatedVal := &graph.Value{Kind: "number", Raw: "1", Type: "number"}
	testIgnored := &graph.Test{
		Values: []*graph.Value{ignoredArg, unresolvedRet, unrelatedVal},
	}
	aIgnored := newArena()
	aIgnored.wrap(testIgnored)
	if got := aIgnored.depends(unresolvedRet, ignoredArg); got != query.Unknown {
		t.Fatalf("unresolved call argument without summarized return must be Unknown, got %v", got)
	}
	if got := aIgnored.depends(unresolvedRet, unrelatedVal); got != query.False {
		t.Fatalf("unrelated value must not establish dependency, got %v", got)
	}

	// 3. Text vs list: typed text subject with len(s) == 2 produces text "aa", never a list.
	subjText := &graph.Value{Kind: "call", Name: "label", Type: "text"}
	testText := &graph.Test{Checks: []*graph.Check{makeSizeCheck(subjText, "equal", "2")}}
	if got, ok := replayAlternativeForSubject(newArena(), testText, subjText); !ok || got.first.Kind != "text" || got.first.Raw != "aa" {
		t.Fatalf("text subject len(s)==2 expected text \"aa\", got %+v (ok=%v)", got, ok)
	}

	// 4. Large length len(x) == 1000000 -> MUST abstain without large allocation or prose fabrication.
	subjHuge := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	testHuge := &graph.Test{Checks: []*graph.Check{makeSizeCheck(subjHuge, "equal", "1000000")}}
	if got, ok := replayAlternativeForSubject(newArena(), testHuge, subjHuge); ok {
		t.Fatalf("len(x)==1000000 must abstain without fabricating prose, got %+v", got)
	}

	// 5. Unresolved type -> MUST abstain (do not guess collection from size or text from presence).
	subjUntyped := &graph.Value{Kind: "call", Name: "mystery", Type: ""}
	testUntyped := &graph.Test{Checks: []*graph.Check{makeSizeCheck(subjUntyped, "equal", "2")}}
	if got, ok := replayAlternativeForSubject(newArena(), testUntyped, subjUntyped); ok {
		t.Fatalf("untyped subject len(x)==2 must abstain, got %+v", got)
	}

	// 6. Result-dependent control (e.g. if x: fail()) -> MUST abstain.
	subjCtrl := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	testCtrl := &graph.Test{Checks: []*graph.Check{
		makeSizeCheck(subjCtrl, "equal", "2"),
		{Kind: "constant", Variant: "always_false", Controls: []*graph.Value{subjCtrl}},
	}}
	if got, ok := replayAlternativeForSubject(newArena(), testCtrl, subjCtrl); ok {
		t.Fatalf("branch-dependent failure on subject must abstain, got %+v", got)
	}

	// 7. Projected object member type: typeof p == "object" && typeof p.name == "string"
	// must produce a concrete candidate {"name":""} that passes BOTH checks, NEVER {}.
	subjObj := &graph.Value{Kind: "call", Name: "read"}
	memberName := &graph.Value{Kind: "member", Name: "name", Args: []*graph.Value{subjObj}, Deps: []*graph.Value{subjObj}}
	testObj := &graph.Test{
		Values: []*graph.Value{subjObj, memberName},
		Checks: []*graph.Check{
			{Kind: "type", Operands: []*graph.Value{subjObj, {Kind: "text", Raw: "object"}}},
			{Kind: "type", Operands: []*graph.Value{memberName, {Kind: "text", Raw: "string"}}},
		},
	}
	aObj := newArena()
	aObj.wrap(testObj)
	if got, ok := replayAlternativeForSubject(aObj, testObj, subjObj); !ok || got.first.Kind != "object" || got.first.Raw != `{"name":""}` {
		t.Fatalf("projected member type expected validated object {\"name\":\"\"}, got %+v (ok=%v)", got, ok)
	}

	// 8. Contradictory projected member types (string AND number) -> MUST withhold.
	testContra := &graph.Test{
		Values: []*graph.Value{subjObj, memberName},
		Checks: []*graph.Check{
			{Kind: "type", Operands: []*graph.Value{subjObj, {Kind: "text", Raw: "object"}}},
			{Kind: "type", Operands: []*graph.Value{memberName, {Kind: "text", Raw: "string"}}},
			{Kind: "type", Operands: []*graph.Value{memberName, {Kind: "text", Raw: "number"}}},
		},
	}
	aContra := newArena()
	aContra.wrap(testContra)
	if got, ok := replayAlternativeForSubject(aContra, testContra, subjObj); ok {
		t.Fatalf("contradictory member types must withhold, got %+v", got)
	}

	// 9. Paired nonempty (isNotEmpty) vs present (isNotNull) for collection and text:
	// nonempty MUST reject [] and "" and admit [""] / "a", while present admits [] / "".
	subjCol := &graph.Value{Kind: "call", Name: "items", Type: "collection"}
	testColNonEmpty := &graph.Test{Checks: []*graph.Check{{Kind: "nonempty", Operands: []*graph.Value{subjCol}}}}
	if got, ok := replayAlternativeForSubject(newArena(), testColNonEmpty, subjCol); !ok || got.first.Kind != "collection" || got.first.Raw == "[]" || got.first.Raw != `[""]` {
		t.Fatalf("nonempty collection must reject [] and return [\"\"], got %+v (ok=%v)", got, ok)
	}
	testColPresent := &graph.Test{Checks: []*graph.Check{{Kind: "present", Operands: []*graph.Value{subjCol}}}}
	if got, ok := replayAlternativeForSubject(newArena(), testColPresent, subjCol); !ok || got.first.Kind != "collection" || got.first.Raw != "[]" {
		t.Fatalf("present collection expected [], got %+v (ok=%v)", got, ok)
	}

	subjTxt := &graph.Value{Kind: "call", Name: "label", Type: "text"}
	testTxtNonEmpty := &graph.Test{Checks: []*graph.Check{{Kind: "nonempty", Operands: []*graph.Value{subjTxt}}}}
	if got, ok := replayAlternativeForSubject(newArena(), testTxtNonEmpty, subjTxt); !ok || got.first.Kind != "text" || got.first.Raw == "" || got.first.Raw != "a" {
		t.Fatalf("nonempty text must reject \"\" and return \"a\", got %+v (ok=%v)", got, ok)
	}
	testTxtPresent := &graph.Test{Checks: []*graph.Check{{Kind: "present", Operands: []*graph.Value{subjTxt}}}}
	if got, ok := replayAlternativeForSubject(newArena(), testTxtPresent, subjTxt); !ok || got.first.Kind != "text" || got.first.Raw != "" {
		t.Fatalf("present text expected \"\", got %+v (ok=%v)", got, ok)
	}

	// Ambiguous kind (number) under nonempty -> MUST abstain (Unknown).
	subjNum := &graph.Value{Kind: "call", Name: "count", Type: "number"}
	testNumNonEmpty := &graph.Test{Checks: []*graph.Check{{Kind: "nonempty", Operands: []*graph.Value{subjNum}}}}
	if got, ok := replayAlternativeForSubject(newArena(), testNumNonEmpty, subjNum); ok {
		t.Fatalf("nonempty on ambiguous number kind must abstain, got %+v", got)
	}
}

func TestIdleSiblingEqualityNeverGroundsAdvice(t *testing.T) {
	lowerFile := func(src string) []*graph.Test {
		t.Helper()
		idx := index.New(nil, nil)
		if err := idx.Add("prod.py", []byte("def calc(x):\n    return x\n")); err != nil {
			t.Fatal(err)
		}
		if err := idx.Add("test_ground.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		lowered, readErr := idx.Open().Tests("test_ground.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return lowered
	}
	findTest := func(tests []*graph.Test, name string) *graph.Test {
		for _, gt := range tests {
			if gt.Name == name {
				return gt
			}
		}
		t.Fatalf("missing test %q", name)
		return nil
	}

	// Idle sibling equality after unconditional return must NOT ground advice.
	idleTests := lowerFile(`from prod import calc
def test_weak():
    assert calc("ok") is not None
def test_sibling_idle():
    return
    assert calc("ok") == "ok"
`)
	weakIdle := findTest(idleTests, "test_weak")
	if len(weakIdle.Operations) != 1 {
		t.Fatalf("expected 1 op in test_weak, got %d", len(weakIdle.Operations))
	}
	if ans, _, ok := groundedExpectedForOperation(idleTests, weakIdle, weakIdle.Operations[0]); ok {
		t.Fatalf("idle sibling equality must not ground advice, got %+v", ans)
	}

	// Expected-failure sibling equality (e.g. pytest.raises) must NOT ground advice,
	// including when nested inside synchronous try/finally or except blocks.
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "direct",
			body: "    with pytest.raises(ValueError):\n        assert calc(\"ok\") == \"wrong\"\n",
		},
		{
			name: "nested_finally",
			body: "    with pytest.raises(AssertionError):\n        try:\n            pass\n        finally:\n            assert calc(\"ok\") == \"wrong\"\n",
		},
		{
			name: "nested_except",
			body: "    with pytest.raises(AssertionError):\n        try:\n            raise ValueError(\"x\")\n        except ValueError:\n            assert calc(\"ok\") == \"wrong\"\n",
		},
	} {
		t.Run("expected_failure_"+tc.name, func(t *testing.T) {
			efTests := lowerFile("import pytest\nfrom prod import calc\ndef test_weak():\n    assert calc(\"ok\") is not None\ndef test_sibling_raises():\n" + tc.body)
			weakEF := findTest(efTests, "test_weak")
			if len(weakEF.Operations) != 1 {
				t.Fatalf("expected 1 op in test_weak, got %d", len(weakEF.Operations))
			}
			if ans, _, ok := groundedExpectedForOperation(efTests, weakEF, weakEF.Operations[0]); ok {
				t.Fatalf("%s expected_failure sibling equality must not ground advice, got %+v", tc.name, ans)
			}
		})
	}

	// Mixed live + disqualified nested finally inside the SAME sibling test:
	// verify the protected check is retained (non-idle) and excluded while the
	// live check in the same sibling grounds the exact value and source line.
	sameSiblingTests := lowerFile(`import pytest
from prod import calc
def test_weak():
    assert calc("ok") is not None
def test_sibling_same():
    with pytest.raises(AssertionError):
        try:
            pass
        finally:
            assert calc("ok") == "wrong"
    assert calc("ok") == "ok"
`)
	weakSame := findTest(sameSiblingTests, "test_weak")
	sibSame := findTest(sameSiblingTests, "test_sibling_same")
	var eqCount int
	var protectedRetained, liveRetained bool
	for _, ck := range sibSame.Checks {
		if ck.Kind != "equal" {
			continue
		}
		eqCount++
		switch ck.Span.Line {
		case 10:
			protectedRetained = !sibSame.IsIdle(ck) && inExpectedFailureScope(sibSame, ck)
		case 11:
			liveRetained = !sibSame.IsIdle(ck) && !inExpectedFailureScope(sibSame, ck)
		}
	}
	if eqCount != 2 || !protectedRetained || !liveRetained {
		t.Fatalf("expected 2 equal checks (protected line 10 + live line 11) in test_sibling_same: eqCount=%d protected=%t live=%t checks=%+v",
			eqCount, protectedRetained, liveRetained, sibSame.Checks)
	}
	if ans, span, ok := groundedExpectedForOperation(sameSiblingTests, weakSame, weakSame.Operations[0]); !ok || ans.Raw != "ok" || span.Line != 11 {
		t.Fatalf("same-sibling live+protected expected grounded (\"ok\", line 11), got (%+v, line %d, ok=%v)", ans, span.Line, ok)
	}

	// Ordinary synchronous cleanup (try/finally) and ordinary handler (except)
	// outside pytest.raises DO ground advice.
	for _, tc := range []struct {
		name     string
		body     string
		wantLine int
	}{
		{
			name:     "ordinary_finally",
			body:     "    try:\n        pass\n    finally:\n        assert calc(\"ok\") == \"ok\"\n",
			wantLine: 8,
		},
		{
			name:     "ordinary_except",
			body:     "    try:\n        raise ValueError(\"x\")\n    except ValueError:\n        assert calc(\"ok\") == \"ok\"\n",
			wantLine: 8,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tests := lowerFile("from prod import calc\ndef test_weak():\n    assert calc(\"ok\") is not None\ndef test_sibling():\n" + tc.body)
			weak := findTest(tests, "test_weak")
			if ans, span, ok := groundedExpectedForOperation(tests, weak, weak.Operations[0]); !ok || ans.Raw != "ok" || span.Line != tc.wantLine {
				t.Fatalf("%s outside raises expected grounded (\"ok\", line %d), got (%+v, line %d, ok=%v)", tc.name, tc.wantLine, ans, span.Line, ok)
			}
		})
	}

	// Deferred cleanup body (t.Cleanup) registered inside assert.Panics runs at
	// test teardown (parented under body, not expected_failure), distinct from
	// synchronous equality inside the assert.Panics callback.
	idxGo := index.New(map[string]bool{"g_test.go": true}, nil)
	if err := idxGo.Add("g_test.go", []byte(`package p
import ("testing"; "github.com/stretchr/testify/assert")
func calc(s string) string { return s }
func TestWeak(t *testing.T) {
	assert.NotEmpty(t, calc("ok"))
}
func TestSiblingDeferred(t *testing.T) {
	assert.Panics(t, func() {
		t.Cleanup(func() {
			assert.Equal(t, "ok", calc("ok"))
		})
		assert.Equal(t, "wrong", calc("ok"))
		panic("boom")
	})
}
`)); err != nil {
		t.Fatal(err)
	}
	goTests, err := idxGo.Open().Tests("g_test.go", graph.FileLimit)
	if err != nil {
		t.Fatal(err)
	}
	sibDeferred := findTest(goTests, "TestSiblingDeferred")
	var sawDeferredCheck, sawSyncProtectedCheck bool
	for _, ck := range sibDeferred.Checks {
		switch ck.Span.Line {
		case 10:
			sawDeferredCheck = true
			if inExpectedFailureScope(sibDeferred, ck) {
				t.Fatal("deferred t.Cleanup check (line 10) must not be treated as inside expected_failure")
			}
		case 12:
			sawSyncProtectedCheck = true
			if !inExpectedFailureScope(sibDeferred, ck) {
				t.Fatal("synchronous check inside assert.Panics (line 12) must be inside expected_failure")
			}
		}
	}
	if !sawDeferredCheck || !sawSyncProtectedCheck {
		t.Fatalf("expected both deferred (line 10) and synchronous protected (line 12) checks, got %+v", sibDeferred.Checks)
	}

	// Paired reachable sibling equality DOES ground advice.
	liveTests := lowerFile(`from prod import calc
def test_weak():
    assert calc("ok") is not None
def test_sibling_live():
    assert calc("ok") == "ok"
`)
	weakLive := findTest(liveTests, "test_weak")
	if len(weakLive.Operations) != 1 {
		t.Fatalf("expected 1 op in test_weak, got %d", len(weakLive.Operations))
	}
	if ans, _, ok := groundedExpectedForOperation(liveTests, weakLive, weakLive.Operations[0]); !ok || ans.Raw != "ok" {
		t.Fatalf("reachable sibling equality expected grounded \"ok\", got %+v (ok=%v)", ans, ok)
	}
}
