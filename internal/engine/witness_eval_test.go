package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestAdmitsTypedReplayAndUnknownPreservation(t *testing.T) {
	// Known collection with only a presence check admits [] (collection), never "".
	listSubj := &graph.Value{Kind: "call", Name: "items", Type: "collection", Raw: "items()"}
	listPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{listSubj}}
	listTest := &graph.Test{Name: "test_list", Checks: []*graph.Check{listPresent}}
	listObs := &observation{test: listTest, result: listSubj, checks: []*graph.Check{listPresent}}

	ans, _, got := evalAdmits(query.True, listObs, "empty")
	if got != query.True || ans.Kind != "collection" || ans.Raw != "[]" {
		t.Fatalf("known collection empty: got (%s, %+v), want (True, {collection []})", got, ans)
	}

	// Known string with only a presence check admits "" (text).
	strSubj := &graph.Value{Kind: "call", Name: "name", Type: "text", Raw: "name()"}
	strPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{strSubj}}
	strTest := &graph.Test{Name: "test_str", Checks: []*graph.Check{strPresent}}
	strObs := &observation{test: strTest, result: strSubj, checks: []*graph.Check{strPresent}}

	ans, _, got = evalAdmits(query.True, strObs, "empty")
	if got != query.True || ans.Kind != "text" || ans.Raw != "" {
		t.Fatalf("known text empty: got (%s, %+v), want (True, {text \"\"})", got, ans)
	}

	// Adding an exact equality check definitively rejects empty (False).
	strEqual := &graph.Check{Kind: "equal", Operands: []*graph.Value{strSubj, {Kind: "text", Raw: `"ok"`}}}
	strictObs := &observation{test: strTest, result: strSubj, checks: []*graph.Check{strPresent, strEqual}}
	if _, _, got := evalAdmits(query.True, strictObs, "empty"); got != query.False {
		t.Fatalf("strict text empty: got %s, want False", got)
	}

	// Incompatible result type stays Unknown (never False or guessed).
	objSubj := &graph.Value{Kind: "call", Name: "obj", Type: "object", Raw: "obj()"}
	objPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{objSubj}}
	objObs := &observation{test: &graph.Test{Name: "test_obj", Checks: []*graph.Check{objPresent}}, result: objSubj, checks: []*graph.Check{objPresent}}
	if _, _, got := evalAdmits(query.True, objObs, "empty"); got != query.Unknown {
		t.Fatalf("object empty: got %s, want Unknown", got)
	}
	if _, _, got := evalAdmits(query.True, strObs, "zero"); got != query.Unknown {
		t.Fatalf("text zero: got %s, want Unknown", got)
	}
	if _, _, got := evalAdmits(query.True, strObs, "false"); got != query.Unknown {
		t.Fatalf("text false: got %s, want Unknown", got)
	}

	// Untyped subject with presence-only check stays Unknown.
	untypedSubj := &graph.Value{Kind: "call", Name: "f", Raw: "f()"}
	untypedPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{untypedSubj}}
	untypedObs := &observation{test: &graph.Test{Name: "test_untyped", Checks: []*graph.Check{untypedPresent}}, result: untypedSubj, checks: []*graph.Check{untypedPresent}}
	if _, _, got := evalAdmits(query.True, untypedObs, "empty"); got != query.Unknown {
		t.Fatalf("untyped empty: got %s, want Unknown", got)
	}

	// Unmodeled check in observation stays Unknown.
	unmodeledObs := &observation{
		test:   strTest,
		result: strSubj,
		checks: []*graph.Check{strPresent, {Kind: "condition", Operands: []*graph.Value{strSubj}}},
	}
	if _, _, got := evalAdmits(query.True, unmodeledObs, "empty"); got != query.Unknown {
		t.Fatalf("unmodeled check: got %s, want Unknown", got)
	}

	// Non-isolated / unresolved observation stays Unknown.
	if _, _, got := evalAdmits(query.Unknown, strObs, "empty"); got != query.Unknown {
		t.Fatalf("non-isolated Unknown: got %s, want Unknown", got)
	}
	if _, _, got := evalAdmits(query.False, strObs, "empty"); got != query.Unknown {
		t.Fatalf("non-isolated False: got %s, want Unknown", got)
	}

	// Empty candidate set (argument_echo with no literal args) stays Unknown, not False.
	if _, _, got := evalAdmits(query.True, strObs, "argument_echo"); got != query.Unknown {
		t.Fatalf("empty argument_echo: got %s, want Unknown", got)
	}
}

func TestAdmitsEndToEndTypedWitnessAndPolarity(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"prod.py": `
def get_list() -> list:
    return [1, 2]

def get_text() -> str:
    return "ok"

def get_num() -> int:
    return 5

def get_flag() -> bool:
    return True

def echo_num(x: int) -> int:
    return x + 1

def echo_pair(x: int, y: int) -> int:
    return x + y

def get_opaque():
    return object()
`,
		"test_admits.py": `from prod import get_list, get_text, get_num, get_flag, echo_num, echo_pair, get_opaque

def test_known_list_presence():
    xs = get_list()
    assert xs is not None

def test_known_text_presence():
    s = get_text()
    assert s is not None

def test_known_text_rejected():
    s = get_text()
    assert s is not None
    assert s == "ok"

def test_unresolved_helper():
    s = get_text()
    assert s is not None
    unknown_check(s)

def test_untyped_presence():
    x = get_opaque()
    assert x is not None

def test_zero_accept():
    n = get_num()
    assert n >= 0

def test_zero_reject():
    n = get_num()
    assert n > 0

def test_false_accept():
    flag = get_flag()
    assert flag is not None

def test_false_reject():
    flag = get_flag()
    assert flag == True

def test_echo_accept():
    res = echo_num(7)
    assert res > 0

def test_echo_reject_second_check():
    res = echo_num(7)
    assert res > 0
    assert res == 10

def test_echo_unresolved_arg():
    res = echo_pair(7, unknown_val())
    assert res == 10
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"add", "."}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}

	const posRules = `schema: thinmint.rules/v1
rules:
- id: WE_EMPTY_POS
  title: Observation admits empty
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, empty]
  witness: typed_value
  risk: empty passes
  advice: strengthen check
- id: WE_ZERO_POS
  title: Observation admits zero
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, zero]
  witness: typed_value
  risk: zero passes
  advice: strengthen check
- id: WE_FALSE_POS
  title: Observation admits false
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, "false"]
  witness: typed_value
  risk: false passes
  advice: strengthen check
- id: WE_ECHO_POS
  title: Observation admits argument echo
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, argument_echo]
  witness: typed_value
  risk: argument echo passes
  advice: strengthen check
`
	const bothRules = posRules + `- id: WE_EMPTY_NEG
  title: Observation rejects empty
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      not:
        fact: [admits, group, empty]
  witness: typed_value
  risk: probe
  advice: probe
- id: WE_ZERO_NEG
  title: Observation rejects zero
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      not:
        fact: [admits, group, zero]
  witness: typed_value
  risk: probe
  advice: probe
- id: WE_FALSE_NEG
  title: Observation rejects false
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      not:
        fact: [admits, group, "false"]
  witness: typed_value
  risk: probe
  advice: probe
- id: WE_ECHO_NEG
  title: Observation rejects argument echo
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      not:
        fact: [admits, group, argument_echo]
  witness: typed_value
  risk: probe
  advice: probe
`
	posPlan, err := query.Compile([]query.Source{{Name: "pos.yaml", Data: []byte(posRules)}}, Registry())
	if err != nil {
		t.Fatalf("compile pos rules: %v", err)
	}
	bothPlan, err := query.Compile([]query.Source{{Name: "both.yaml", Data: []byte(bothRules)}}, Registry())
	if err != nil {
		t.Fatalf("compile both rules: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	// 1. Positive scan: verify validated typed witnesses and decisive check spans across all 4 modes.
	rep, err := Scan(posPlan, Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if rep.Run.Tests != 12 {
		t.Fatalf("expected 12 discovered tests, got %d", rep.Run.Tests)
	}

	byTest := map[string]map[string]Finding{}
	for _, g := range rep.Groups {
		if byTest[g.Test] == nil {
			byTest[g.Test] = map[string]Finding{}
		}
		for _, f := range g.Findings {
			byTest[g.Test][f.Rule.ID] = f
		}
	}

	wantPos := []struct {
		test     string
		ruleID   string
		wantType string
		wantVal  string
		wantLine int
	}{
		{"test_known_list_presence", "WE_EMPTY_POS", "collection", "[]", 5},
		{"test_known_text_presence", "WE_EMPTY_POS", "text", "", 9},
		{"test_zero_accept", "WE_ZERO_POS", "number", "0", 27},
		{"test_false_accept", "WE_FALSE_POS", "bool", "false", 35},
		{"test_echo_accept", "WE_ECHO_POS", "number", "7", 43},
	}
	for _, tc := range wantPos {
		f, ok := byTest[tc.test][tc.ruleID]
		if !ok {
			t.Fatalf("expected %s on %s, got %+v", tc.ruleID, tc.test, byTest[tc.test])
		}
		if f.Witness == nil || f.Witness.Type != tc.wantType || f.Witness.Value != tc.wantVal {
			t.Fatalf("%s/%s witness = %+v, want {%s %q}", tc.test, tc.ruleID, f.Witness, tc.wantType, tc.wantVal)
		}
		if f.Evidence == "" || f.Span.Path != "test_admits.py" || f.Span.Line != tc.wantLine {
			t.Fatalf("%s/%s span/evidence = (%s:%d, %q), want (test_admits.py:%d, non-empty)", tc.test, tc.ruleID, f.Span.Path, f.Span.Line, f.Evidence, tc.wantLine)
		}
	}

	// Rejected, unresolved, and untyped cases emit no positive scan finding.
	for _, name := range []string{
		"test_known_text_rejected",
		"test_unresolved_helper",
		"test_untyped_presence",
		"test_zero_reject",
		"test_false_reject",
		"test_echo_reject_second_check",
		"test_echo_unresolved_arg",
	} {
		if len(byTest[name]) != 0 {
			t.Fatalf("expected no positive scan finding for %s, got %+v", name, byTest[name])
		}
	}

	// 2. ExplainRule under both polarities across every retained mode.
	wantPolarity := []struct {
		test    string
		posRule string
		negRule string
		pos     query.Truth
		neg     query.Truth
	}{
		{"test_known_list_presence", "WE_EMPTY_POS", "WE_EMPTY_NEG", query.True, query.False},
		{"test_known_text_presence", "WE_EMPTY_POS", "WE_EMPTY_NEG", query.True, query.False},
		{"test_known_text_rejected", "WE_EMPTY_POS", "WE_EMPTY_NEG", query.False, query.True},
		{"test_unresolved_helper", "WE_EMPTY_POS", "WE_EMPTY_NEG", query.Unknown, query.Unknown},
		{"test_untyped_presence", "WE_EMPTY_POS", "WE_EMPTY_NEG", query.Unknown, query.Unknown},
		{"test_zero_accept", "WE_ZERO_POS", "WE_ZERO_NEG", query.True, query.False},
		{"test_zero_reject", "WE_ZERO_POS", "WE_ZERO_NEG", query.False, query.True},
		{"test_known_text_presence", "WE_ZERO_POS", "WE_ZERO_NEG", query.Unknown, query.Unknown},
		{"test_false_accept", "WE_FALSE_POS", "WE_FALSE_NEG", query.True, query.False},
		{"test_false_reject", "WE_FALSE_POS", "WE_FALSE_NEG", query.False, query.True},
		{"test_known_text_presence", "WE_FALSE_POS", "WE_FALSE_NEG", query.Unknown, query.Unknown},
		{"test_echo_accept", "WE_ECHO_POS", "WE_ECHO_NEG", query.True, query.False},
		{"test_echo_reject_second_check", "WE_ECHO_POS", "WE_ECHO_NEG", query.False, query.True},
		{"test_echo_unresolved_arg", "WE_ECHO_POS", "WE_ECHO_NEG", query.Unknown, query.Unknown},
	}
	for _, tc := range wantPolarity {
		target := "test_admits.py::" + tc.test
		posWhy, err := ExplainRule(bothPlan, Options{Workers: 1}, tc.posRule, target)
		if err != nil {
			t.Fatalf("ExplainRule(%s, %s): %v", tc.posRule, target, err)
		}
		if len(posWhy.Bindings) == 0 || posWhy.Bindings[0].Truth != tc.pos {
			t.Fatalf("%s %s: got bindings=%+v, want truth=%s", tc.test, tc.posRule, posWhy.Bindings, tc.pos)
		}
		negWhy, err := ExplainRule(bothPlan, Options{Workers: 1}, tc.negRule, target)
		if err != nil {
			t.Fatalf("ExplainRule(%s, %s): %v", tc.negRule, target, err)
		}
		if len(negWhy.Bindings) == 0 || negWhy.Bindings[0].Truth != tc.neg {
			t.Fatalf("%s %s: got bindings=%+v, want truth=%s", tc.test, tc.negRule, negWhy.Bindings, tc.neg)
		}
	}
}

func TestProvenAnswerWitnessOrderingAndLimits(t *testing.T) {
	aOne := provenAnswer{op: "admits", obsID: "obs1", mode: "one", ans: number(1), assumption: "a"}
	aZero := provenAnswer{op: "admits", obsID: "obs1", mode: "zero", ans: number(0), assumption: "a"}

	w1, ok1 := provenAnswerWitness([]provenAnswer{aOne, aZero})
	w2, ok2 := provenAnswerWitness([]provenAnswer{aZero, aOne})
	if !ok1 || !ok2 || w1 == nil || w2 == nil {
		t.Fatalf("expected valid witnesses, got (%+v,%v) (%+v,%v)", w1, ok1, w2, ok2)
	}
	if w1.Type != "number" || w1.Value != "0" || w1.Type != w2.Type || w1.Value != w2.Value || w1.Assumptions != w2.Assumptions {
		t.Fatalf("expected order-independent {number 0} witness, got w1=%+v w2=%+v", w1, w2)
	}

	// Mixed ops preserve both in alternatives (never drops either).
	mixed, ok := provenAnswerWitness([]provenAnswer{
		aZero,
		{op: "other", obsID: "obs1", mode: "reversed", ans: answer{"text", "ba"}, assumption: "b"},
	})
	if !ok || mixed == nil || mixed.Type != "alternatives" {
		t.Fatalf("expected alternatives for mixed evidence, got %+v (ok=%v)", mixed, ok)
	}

	// Distinct observations preserve alternatives.
	distinct, ok := provenAnswerWitness([]provenAnswer{
		aZero,
		{op: "admits", obsID: "obs2", mode: "one", ans: number(1), assumption: "a"},
	})
	if !ok || distinct == nil || distinct.Type != "alternatives" {
		t.Fatalf("expected alternatives for distinct observations, got %+v (ok=%v)", distinct, ok)
	}

	// Oversized combined evidence respects the 16384-byte limit.
	huge := string(make([]byte, maxCombinedReplacementBytes+1))
	if _, ok := provenAnswerWitness([]provenAnswer{
		{op: "admits", obsID: "obs1", mode: "empty", ans: answer{"text", ""}, assumption: "a"},
		{op: "admits", obsID: "obs1", mode: "argument_echo", ans: answer{"text", huge}, assumption: "a"},
	}); ok {
		t.Fatalf("expected combined evidence limit to reject oversized witness")
	}
}

func TestDomainReplayMixedUnknownAndFalseOrderIndependence(t *testing.T) {
	// A non-ASCII text candidate causes length constraint to evaluate to Unknown,
	// while a mismatched equal constraint evaluates to False. Both check orders
	// must yield False; a True check paired with an Unknown check must yield
	// Unknown in both orders.
	nonASCII := answer{"text", "é"}
	unkCheck := constraint{op: "length", want: number(1)}
	falseCheck := constraint{op: "equal", want: answer{"text", "other"}}
	trueCheck := constraint{op: "present"}

	if got := unkCheck.eval(nonASCII); got != query.Unknown {
		t.Fatalf("precondition failed: length on non-ASCII = %s, want Unknown", got)
	}
	if got := falseCheck.eval(nonASCII); got != query.False {
		t.Fatalf("precondition failed: equal mismatch = %s, want False", got)
	}

	if got := (domain{kind: "text", checks: []constraint{unkCheck, falseCheck}}).replay(nonASCII); got != query.False {
		t.Fatalf("[Unknown, False]: got %s, want False", got)
	}
	if got := (domain{kind: "text", checks: []constraint{falseCheck, unkCheck}}).replay(nonASCII); got != query.False {
		t.Fatalf("[False, Unknown]: got %s, want False", got)
	}
	if got := (domain{kind: "text", checks: []constraint{unkCheck, trueCheck}}).replay(nonASCII); got != query.Unknown {
		t.Fatalf("[Unknown, True]: got %s, want Unknown", got)
	}
	if got := (domain{kind: "text", checks: []constraint{trueCheck, unkCheck}}).replay(nonASCII); got != query.Unknown {
		t.Fatalf("[True, Unknown]: got %s, want Unknown", got)
	}
}

func TestAdmitsChoiceSubjectsCompileValidationAndPairPolarity(t *testing.T) {
	reg := Registry()
	invalidRules := []struct {
		name string
		yaml string
	}{
		{
			name: "test_with_swapped",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_TEST_SWAPPED
  title: Invalid test subject
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, test, swapped]
  witness: typed_value
  risk: probe
  advice: probe
`,
		},
		{
			name: "observation_with_swapped",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_OBS_SWAPPED
  title: Invalid observation mode
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, swapped]
  witness: typed_value
  risk: probe
  advice: probe
`,
		},
		{
			name: "case_pair_with_empty",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_PAIR_EMPTY
  title: Invalid pair mode
  scope: family
  severity: low
  claim: admits
  select:
    from: family.pairs
    as: item
    where:
      fact: [admits, item, empty]
  witness: case_matrix
  risk: probe
  advice: probe
`,
		},
		{
			name: "observation_with_both_missing",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_OBS_MISSING
  title: Invalid observation mode
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, both_missing]
  witness: typed_value
  risk: probe
  advice: probe
`,
		},
		{
			name: "check_with_empty",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_CHECK_EMPTY
  title: Invalid check mode
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      fact: [admits, item, empty]
  witness: typed_value
  risk: probe
  advice: probe
`,
		},
		{
			name: "observation_with_omit_write",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_OBS_OMIT_WRITE
  title: Invalid observation mode
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, omit_write]
  witness: typed_value
  risk: probe
  advice: probe
`,
		},
		{
			name: "operation_with_empty",
			yaml: `schema: thinmint.rules/v1
rules:
- id: BAD_OP_EMPTY
  title: Invalid operation mode
  scope: test
  severity: low
  claim: admits
  select:
    from: test.operations
    as: item
    where:
      fact: [admits, item, empty]
  witness: effect_trace
  risk: probe
  advice: probe
`,
		},
	}
	for _, tc := range invalidRules {
		if _, err := query.Compile([]query.Source{{Name: tc.name + ".yaml", Data: []byte(tc.yaml)}}, reg); err == nil {
			t.Fatalf("%s: expected compile error for mismatched subject/mode, got nil", tc.name)
		}
	}
	// Missing subject mapping in ChoiceSubjects must fail closed at compile time and in ValidateRegistryClasses.
	brokenReg := Registry()
	delete(brokenReg.ChoiceSubjects["admits"], "empty")
	if err := ValidateRegistryClasses(brokenReg); err == nil {
		t.Fatalf("expected ValidateRegistryClasses to fail when ChoiceSubjects is missing a choice")
	}
	const validEmptyRule = `schema: thinmint.rules/v1
rules:
- id: MISSING_SUBJECT_MAP
  title: Missing subject map
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      fact: [admits, group, empty]
  witness: typed_value
  risk: probe
  advice: probe
`
	if _, err := query.Compile([]query.Source{{Name: "missing.yaml", Data: []byte(validEmptyRule)}}, brokenReg); err == nil {
		t.Fatalf("expected compile error when ChoiceSubjects omits a choice mapping")
	}

	// Valid CasePair swapped rules (both positive and negated polarity) compile and preserve Unknown.
	const pairRules = `schema: thinmint.rules/v1
rules:
- id: PAIR_POS
  title: Pair admits swapped
  scope: family
  severity: low
  claim: admits
  select:
    from: family.pairs
    as: item
    where:
      fact: [admits, item, swapped]
  witness: case_matrix
  risk: probe
  advice: probe
- id: PAIR_NEG
  title: Pair rejects swapped
  scope: family
  severity: low
  claim: admits
  select:
    from: family.pairs
    as: item
    where:
      not:
        fact: [admits, item, swapped]
  witness: case_matrix
  risk: probe
  advice: probe
`
	plan, err := query.Compile([]query.Source{{Name: "pair.yaml", Data: []byte(pairRules)}}, reg)
	if err != nil {
		t.Fatalf("compile pair rules: %v", err)
	}

	// Construct interchangeable, distinct-exact, and unresolved-helper CasePairs.
	opA := &graph.Operation{Name: "score", Production: true, Target: "prod.score"}
	opB := &graph.Operation{Name: "score", Production: true, Target: "prod.score"}
	valA := &graph.Value{Kind: "call", Name: "score", Type: "number", Origin: opA}
	valB := &graph.Value{Kind: "call", Name: "score", Type: "number", Origin: opB}
	opA.Results = []*graph.Value{valA}
	opB.Results = []*graph.Value{valB}

	testSwapA := &graph.Test{
		Name:       "test_a",
		Operations: []*graph.Operation{opA},
		Checks:     []*graph.Check{{Kind: "gt", Operands: []*graph.Value{valA, {Kind: "number", Raw: "0"}}}},
	}
	testSwapB := &graph.Test{
		Name:       "test_b",
		Operations: []*graph.Operation{opB},
		Checks:     []*graph.Check{{Kind: "gt", Operands: []*graph.Value{valB, {Kind: "number", Raw: "0"}}}},
	}
	testExactB := &graph.Test{
		Name:       "test_exact_b",
		Operations: []*graph.Operation{opB},
		Checks:     []*graph.Check{{Kind: "equal", Operands: []*graph.Value{valB, {Kind: "number", Raw: "7"}}}},
	}
	testUnresB := &graph.Test{
		Name:       "test_unres_b",
		Operations: []*graph.Operation{opB},
		Checks:     []*graph.Check{{Kind: "gt", Operands: []*graph.Value{valB, {Kind: "number", Raw: "0"}}}},
		Unknowns:   []*graph.Unknown{{Extent: graph.DeclarationExtent, Reason: "unresolved helper"}},
	}

	evalPair := func(ruleID string, aTest, bTest *graph.Test) query.Truth {
		t.Helper()
		a := newArena()
		fam := []*graph.Test{aTest, bTest}
		famNode := a.make("Family", &fam)
		pairNode := a.make("CasePair", &casePair{a: aTest, b: bTest})
		famNode.Fields["pairs"] = []*node{pairNode}
		tr, err := plan.TraceRule(ruleID, "family", fields{"family": famNode}, a.fact)
		if err != nil {
			t.Fatalf("TraceRule(%s): %v", ruleID, err)
		}
		if len(tr.Bindings) != 1 {
			t.Fatalf("%s: expected 1 binding, got %d", ruleID, len(tr.Bindings))
		}
		return tr.Bindings[0].Truth
	}

	// 1. Interchangeable pair: positive True, negated False.
	if got := evalPair("PAIR_POS", testSwapA, testSwapB); got != query.True {
		t.Fatalf("interchangeable PAIR_POS: got %s, want True", got)
	}
	if got := evalPair("PAIR_NEG", testSwapA, testSwapB); got != query.False {
		t.Fatalf("interchangeable PAIR_NEG: got %s, want False", got)
	}
	// 2. Non-interchangeable exact pair: non-exhaustive search stays Unknown under both polarities.
	if got := evalPair("PAIR_POS", testSwapA, testExactB); got != query.Unknown {
		t.Fatalf("exact PAIR_POS: got %s, want Unknown", got)
	}
	if got := evalPair("PAIR_NEG", testSwapA, testExactB); got != query.Unknown {
		t.Fatalf("exact PAIR_NEG: got %s, want Unknown", got)
	}
	// 3. Unresolved helper on either side: stays Unknown under both polarities.
	if got := evalPair("PAIR_POS", testSwapA, testUnresB); got != query.Unknown {
		t.Fatalf("unresolved PAIR_POS: got %s, want Unknown", got)
	}
	if got := evalPair("PAIR_NEG", testSwapA, testUnresB); got != query.Unknown {
		t.Fatalf("unresolved PAIR_NEG: got %s, want Unknown", got)
	}
	// 4. Unsupported mode on CasePair directly returns Unknown.
	if _, got := evalAdmitsPair(&casePair{a: testSwapA, b: testSwapB}, "empty"); got != query.Unknown {
		t.Fatalf("unsupported pair mode: got %s, want Unknown", got)
	}
}
