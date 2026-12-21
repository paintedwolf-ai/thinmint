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

	ans, got := evalAdmits(query.True, listObs, "empty")
	if got != query.True || ans.Kind != "collection" || ans.Raw != "[]" {
		t.Fatalf("known collection empty: got (%s, %+v), want (True, {collection []})", got, ans)
	}

	// Known string with only a presence check admits "" (text).
	strSubj := &graph.Value{Kind: "call", Name: "name", Type: "text", Raw: "name()"}
	strPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{strSubj}}
	strTest := &graph.Test{Name: "test_str", Checks: []*graph.Check{strPresent}}
	strObs := &observation{test: strTest, result: strSubj, checks: []*graph.Check{strPresent}}

	ans, got = evalAdmits(query.True, strObs, "empty")
	if got != query.True || ans.Kind != "text" || ans.Raw != "" {
		t.Fatalf("known text empty: got (%s, %+v), want (True, {text \"\"})", got, ans)
	}

	// Adding an exact equality check definitively rejects empty (False).
	strEqual := &graph.Check{Kind: "equal", Operands: []*graph.Value{strSubj, {Kind: "text", Raw: `"ok"`}}}
	strictObs := &observation{test: strTest, result: strSubj, checks: []*graph.Check{strPresent, strEqual}}
	if _, got := evalAdmits(query.True, strictObs, "empty"); got != query.False {
		t.Fatalf("strict text empty: got %s, want False", got)
	}

	// Incompatible result type stays Unknown (never False or guessed).
	objSubj := &graph.Value{Kind: "call", Name: "obj", Type: "object", Raw: "obj()"}
	objPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{objSubj}}
	objObs := &observation{test: &graph.Test{Name: "test_obj", Checks: []*graph.Check{objPresent}}, result: objSubj, checks: []*graph.Check{objPresent}}
	if _, got := evalAdmits(query.True, objObs, "empty"); got != query.Unknown {
		t.Fatalf("object empty: got %s, want Unknown", got)
	}
	if _, got := evalAdmits(query.True, strObs, "zero"); got != query.Unknown {
		t.Fatalf("text zero: got %s, want Unknown", got)
	}

	// Untyped subject with presence-only check stays Unknown.
	untypedSubj := &graph.Value{Kind: "call", Name: "f", Raw: "f()"}
	untypedPresent := &graph.Check{Kind: "present", Operands: []*graph.Value{untypedSubj}}
	untypedObs := &observation{test: &graph.Test{Name: "test_untyped", Checks: []*graph.Check{untypedPresent}}, result: untypedSubj, checks: []*graph.Check{untypedPresent}}
	if _, got := evalAdmits(query.True, untypedObs, "empty"); got != query.Unknown {
		t.Fatalf("untyped empty: got %s, want Unknown", got)
	}

	// Unmodeled check in observation stays Unknown.
	unmodeledObs := &observation{
		test:   strTest,
		result: strSubj,
		checks: []*graph.Check{strPresent, {Kind: "condition", Operands: []*graph.Value{strSubj}}},
	}
	if _, got := evalAdmits(query.True, unmodeledObs, "empty"); got != query.Unknown {
		t.Fatalf("unmodeled check: got %s, want Unknown", got)
	}

	// Non-isolated / unresolved observation stays Unknown.
	if _, got := evalAdmits(query.Unknown, strObs, "empty"); got != query.Unknown {
		t.Fatalf("non-isolated Unknown: got %s, want Unknown", got)
	}
	if _, got := evalAdmits(query.False, strObs, "empty"); got != query.Unknown {
		t.Fatalf("non-isolated False: got %s, want Unknown", got)
	}

	// Empty candidate set (argument_echo with no literal args) stays Unknown, not False.
	if _, got := evalAdmits(query.True, strObs, "argument_echo"); got != query.Unknown {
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

def get_opaque():
    return object()
`,
		"test_admits.py": `
from prod import get_list, get_text, get_opaque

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

	const posRule = `schema: thinmint.rules/v1
rules:
- id: WE_POS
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
`
	const bothRules = posRule + `- id: WE_NEG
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
`
	posPlan, err := query.Compile([]query.Source{{Name: "pos.yaml", Data: []byte(posRule)}}, Registry())
	if err != nil {
		t.Fatalf("compile pos rule: %v", err)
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

	// 1. Positive scan: verify validated typed witnesses without fabricating any witness for rejections.
	rep, err := Scan(posPlan, Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if rep.Run.Tests != 5 {
		t.Fatalf("expected 5 discovered tests, got %d", rep.Run.Tests)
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

	// Known list -> WE_POS fires with typed collection witness "[]", not "".
	fList, ok := byTest["test_known_list_presence"]["WE_POS"]
	if !ok {
		t.Fatalf("expected WE_POS on test_known_list_presence, got %+v", byTest["test_known_list_presence"])
	}
	if fList.Witness == nil || fList.Witness.Type != "collection" || fList.Witness.Value != "[]" || fList.Evidence == "" || fList.Span.Line == 0 {
		t.Fatalf("expected collection [] witness and evidence on known list, got witness=%+v evidence=%q span=%+v", fList.Witness, fList.Evidence, fList.Span)
	}

	// Known text -> WE_POS fires with typed text witness "".
	fText, ok := byTest["test_known_text_presence"]["WE_POS"]
	if !ok {
		t.Fatalf("expected WE_POS on test_known_text_presence, got %+v", byTest["test_known_text_presence"])
	}
	if fText.Witness == nil || fText.Witness.Type != "text" || fText.Witness.Value != "" || fText.Evidence == "" || fText.Span.Line == 0 {
		t.Fatalf("expected text \"\" witness and evidence on known text, got witness=%+v evidence=%q span=%+v", fText.Witness, fText.Evidence, fText.Span)
	}

	// Rejected, unresolved, and untyped cases emit no positive scan finding.
	for _, name := range []string{"test_known_text_rejected", "test_unresolved_helper", "test_untyped_presence"} {
		if len(byTest[name]) != 0 {
			t.Fatalf("expected no positive scan finding for %s, got %+v", name, byTest[name])
		}
	}

	// 2. ExplainRule under both polarities: verify exact three-valued truth (True / False / Unknown).
	wantPolarity := []struct {
		test string
		pos  query.Truth
		neg  query.Truth
	}{
		{"test_known_list_presence", query.True, query.False},
		{"test_known_text_presence", query.True, query.False},
		{"test_known_text_rejected", query.False, query.True},
		{"test_unresolved_helper", query.Unknown, query.Unknown},
		{"test_untyped_presence", query.Unknown, query.Unknown},
	}
	for _, tc := range wantPolarity {
		target := "test_admits.py::" + tc.test
		posWhy, err := ExplainRule(bothPlan, Options{Workers: 1}, "WE_POS", target)
		if err != nil {
			t.Fatalf("ExplainRule(WE_POS, %s): %v", target, err)
		}
		if len(posWhy.Bindings) == 0 || posWhy.Bindings[0].Truth != tc.pos {
			t.Fatalf("%s WE_POS: got bindings=%+v, want truth=%s", tc.test, posWhy.Bindings, tc.pos)
		}
		negWhy, err := ExplainRule(bothPlan, Options{Workers: 1}, "WE_NEG", target)
		if err != nil {
			t.Fatalf("ExplainRule(WE_NEG, %s): %v", target, err)
		}
		if len(negWhy.Bindings) == 0 || negWhy.Bindings[0].Truth != tc.neg {
			t.Fatalf("%s WE_NEG: got bindings=%+v, want truth=%s", tc.test, negWhy.Bindings, tc.neg)
		}
	}
}
