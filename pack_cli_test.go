package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func runCapturingStdout(t *testing.T, args []string) ([]byte, error) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := run(args)
	_ = w.Close()
	os.Stdout = origStdout
	out, readErr := io.ReadAll(r)
	_ = r.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return out, runErr
}

func TestExplicitPackSelectionThroughCLI(t *testing.T) {
	packDir := t.TempDir()
	yamlPred := `schema: thinmint.rules/v1
predicates:
  - name: custom.always_const
    params: [{c: Check}]
    where:
      fact: [check_operator, c, constant]
`
	jsonRule := `{
  "schema": "thinmint.rules/v1",
  "rules": [
    {
      "id": "PACK_CONST",
      "title": "Pack constant check",
      "scope": "test",
      "about": "check",
      "severity": "high",
      "claim": "cannot_fail",
      "risk": "r",
      "advice": "a",
      "witness": "source_span",
      "select": {
        "from": "test.checks",
        "as": "c",
        "where": { "call": ["custom.always_const", "c"] }
      }
    }
  ]
}
`
	manifest := "schema: " + query.PackSchemaVersion + "\nname: cli-pack\nvocabulary: " + query.VocabularyVersion + "\nmodules:\n  - pred.yaml\n  - rule.json\n"
	for name, body := range map[string]string{
		"pack.yaml":       manifest,
		"pred.yaml":       yamlPred,
		"rule.json":       jsonRule,
		"undeclared.yaml": "invalid: [unclosed\n",
	} {
		if err := os.WriteFile(filepath.Join(packDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Validate explicit pack through the real CLI path.
	if _, err := runCapturingStdout(t, []string{"rules", "validate", packDir}); err != nil {
		t.Fatalf("rules validate pack failed: %v", err)
	}

	// 2. Repo with one positive (`test_triv`), one meaningful control (`test_real`),
	// and a hostile pack.yaml inside the scanned checkout that must never auto-load.
	repo := initIdentityRepo(t, map[string]string{
		"test_pack.py": "def test_triv():\n    assert True\n\ndef test_real():\n    x = compute()\n    assert x\n",
		"pack.yaml":    "schema: thinmint.pack/v1\nname: evil\nvocabulary: thinmint.vocab/v0\nmodules:\n  - missing.yaml\n",
	})
	orig, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	// 3. Explicit pack scan via real CLI decodes JSON report and verifies PACK_CONST
	// fires on test_triv ONLY and clears on test_real.
	packOut, err := runCapturingStdout(t, []string{"scan", "--rules-file", packDir, "--format", "json"})
	if err != nil {
		t.Fatalf("scan --rules-file pack failed: %v", err)
	}
	var packRep engine.Report
	if err := json.Unmarshal(packOut, &packRep); err != nil {
		t.Fatalf("decode pack CLI JSON: %v\n%s", err, string(packOut))
	}
	if packRep.Run.Tests != 2 {
		t.Fatalf("pack scan discovered %d tests, want 2", packRep.Run.Tests)
	}
	packHits := map[string][]string{}
	for _, g := range packRep.Groups {
		for _, f := range g.Findings {
			packHits[g.Test] = append(packHits[g.Test], f.Rule.ID)
		}
	}
	if len(packHits["test_triv"]) != 1 || packHits["test_triv"][0] != "PACK_CONST" {
		t.Fatalf("test_triv findings = %v, want [PACK_CONST]", packHits["test_triv"])
	}
	if len(packHits["test_real"]) != 0 {
		t.Fatalf("control test_real unexpectedly flagged: %v", packHits["test_real"])
	}

	// 4. Default scan via the same CLI path ignores checkout pack.yaml and never runs PACK_CONST.
	defOut, err := runCapturingStdout(t, []string{"scan", "--format", "json"})
	if err != nil {
		t.Fatalf("default scan failed (must ignore checkout pack.yaml): %v", err)
	}
	var defRep engine.Report
	if err := json.Unmarshal(defOut, &defRep); err != nil {
		t.Fatalf("decode default CLI JSON: %v\n%s", err, string(defOut))
	}
	if defRep.Run.Tests != 2 {
		t.Fatalf("default scan discovered %d tests, want 2", defRep.Run.Tests)
	}
	for _, g := range defRep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "PACK_CONST" {
				t.Fatalf("default scan unexpectedly emitted pack rule PACK_CONST on %s", g.Test)
			}
		}
	}
}

func TestBundledT681AboutResultWhyNotDistinguishesUnknownFromFalse(t *testing.T) {
	src := `from prod import process

def test_seq_weak():
    xs = process([1, 2])
    assert len(xs) == 2

def test_seq_strong():
    xs = process([1, 2])
    assert len(xs) == 2
    assert 1 in xs
    assert 2 in xs

def test_seq_related_unknown():
    xs = process([1, 2])
    opaque_verify(xs)
    assert len(xs) == 2

def test_seq_unrelated_unknown():
    xs = process([1, 2])
    other = make_other()
    opaque_verify(other)
    assert len(xs) == 2

def test_seq_unresolved_producer():
    xs = unknown_process([1, 2])
    assert len(xs) == 2
`
	repo := initIdentityRepo(t, map[string]string{
		"prod.py":     "def process(xs):\n    return xs\n",
		"test_seq.py": src,
	})
	orig, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan, err := compile("", false)
	if err != nil {
		t.Fatalf("compile bundled catalog: %v", err)
	}

	// Verify T681 uses compiler-owned `about: result`.
	var foundT681 bool
	for _, r := range plan.Rules {
		if r.ID == "T681" {
			foundT681 = true
			if r.About != "result" {
				t.Fatalf("T681 About = %q, want result", r.About)
			}
		}
	}
	if !foundT681 {
		t.Fatal("T681 missing from bundled catalog")
	}

	checkWhyNot := func(testName string) *engine.WhyNotReport {
		t.Helper()
		rep, err := engine.ExplainRule(plan, engine.Options{}, "T681", "test_seq.py::"+testName)
		if err != nil {
			t.Fatalf("ExplainRule(%s): %v", testName, err)
		}
		if len(rep.Bindings) == 0 {
			t.Fatalf("ExplainRule(%s): expected at least 1 binding, got 0", testName)
		}
		return rep
	}
	hasMatch := func(rep *engine.WhyNotReport) bool {
		for _, b := range rep.Bindings {
			if b.Truth == query.True {
				return true
			}
		}
		return false
	}

	// 1. Weak test -> True match.
	weakRep := checkWhyNot("test_seq_weak")
	if !hasMatch(weakRep) {
		t.Fatalf("test_seq_weak: expected Truth=true binding, got %+v", weakRep.Bindings)
	}

	// 2. Strong control -> selected process binding evaluates to definite False
	// (rejected replacement, not replay Unknown) with zero blocking unknowns.
	strongRep := checkWhyNot("test_seq_strong")
	if hasMatch(strongRep) {
		t.Fatalf("test_seq_strong: unexpectedly matched")
	}
	var sawStrongFalse bool
	for _, b := range strongRep.Bindings {
		if len(b.Blocking) != 0 {
			t.Errorf("test_seq_strong: binding %s has unexpected blocking unknowns: %+v", b.SubjectID, b.Blocking)
		}
		if b.Label == "process([1, 2])" && b.Truth == query.False {
			sawStrongFalse = true
		}
	}
	if !sawStrongFalse {
		t.Fatalf("test_seq_strong: expected process([1, 2]) binding to evaluate to definite False, got %+v", strongRep.Bindings)
	}

	// 3. Related unknown on xs -> Unknown abstention with unknown_reaches decisive step and opaque_verify blocking unknown.
	relRep := checkWhyNot("test_seq_related_unknown")
	if hasMatch(relRep) {
		t.Fatalf("test_seq_related_unknown: unexpectedly matched")
	}
	var sawUnknownReaches bool
	for _, b := range relRep.Bindings {
		if b.Truth == query.Unknown && b.Decisive != nil && b.Decisive.Op == "unknown_reaches" && len(b.Blocking) > 0 && b.Blocking[0].Call == "opaque_verify" {
			sawUnknownReaches = true
		}
	}
	if !sawUnknownReaches {
		t.Fatalf("test_seq_related_unknown: expected Unknown binding caused by unknown_reaches with opaque_verify blocking, got %+v", relRep.Bindings)
	}

	// 4. Unrelated unknown on other -> compiler completeness guard passes (require_complete == true)
	// and decisive cause is accepts_sequence (sequence.go rejects extra operations), NOT unknown_reaches.
	unrelRep := checkWhyNot("test_seq_unrelated_unknown")
	var sawCompletePassAndReplayCause bool
	for _, b := range unrelRep.Bindings {
		if b.Label != "process([1, 2])" {
			continue
		}
		if b.Decisive != nil && b.Decisive.Op == "accepts_sequence" {
			for _, st := range b.Steps {
				if st.Op == "require_complete" && st.Truth == query.True {
					sawCompletePassAndReplayCause = true
				}
			}
		}
	}
	if !sawCompletePassAndReplayCause {
		t.Fatalf("test_seq_unrelated_unknown: expected require_complete=true and Decisive=accepts_sequence on process([1, 2]), got %+v", unrelRep.Bindings)
	}

	// 4b. Unresolved producer -> abstains (Unknown) when sequenceResultEstablished
	// cannot establish a sequence result.
	unresProdRep := checkWhyNot("test_seq_unresolved_producer")
	if hasMatch(unresProdRep) {
		t.Fatalf("test_seq_unresolved_producer: unexpectedly matched")
	}
	var sawUnresProdUnknown bool
	for _, b := range unresProdRep.Bindings {
		if b.Label == "unknown_process([1, 2])" && b.Truth == query.Unknown {
			sawUnresProdUnknown = true
		}
	}
	if !sawUnresProdUnknown {
		t.Fatalf("test_seq_unresolved_producer: expected Unknown abstention on unknown_process([1, 2]), got %+v", unresProdRep.Bindings)
	}

	// 5. Real engine ExplainRule on a negated about:check rule distinguishes definite
	// False (positive_constant == true -> not == false) from Unknown abstention
	// (unknown_reaches on check operand -> Truth == unknown).
	negRuleYAML := `schema: thinmint.rules/v1
rules:
  - id: RL_NEG_CHECK
    title: Non-constant check
    scope: test
    about: check
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        not:
          fact: [check_operator, c, constant]
`
	negPlan, err := query.Compile([]query.Source{{Name: "neg.yaml", Data: []byte(negRuleYAML)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile neg rule: %v", err)
	}
	negRepo := initIdentityRepo(t, map[string]string{
		"test_neg.py": "def test_definite_false():\n    assert True\n\ndef test_related_unknown():\n    x = compute()\n    opaque_verify(x)\n    assert x\n\ndef test_unrelated_unknown():\n    x = compute()\n    y = make_other()\n    opaque_verify(y)\n    assert x\n",
	})
	if err := os.Chdir(negRepo); err != nil {
		t.Fatal(err)
	}
	defFalse, err := engine.ExplainRule(negPlan, engine.Options{}, "RL_NEG_CHECK", "test_neg.py::test_definite_false")
	if err != nil || len(defFalse.Bindings) != 1 || defFalse.Bindings[0].Truth != query.False {
		t.Fatalf("test_definite_false: want 1 False binding, err=%v bindings=%+v", err, defFalse.Bindings)
	}
	relUnk, err := engine.ExplainRule(negPlan, engine.Options{}, "RL_NEG_CHECK", "test_neg.py::test_related_unknown")
	if err != nil || len(relUnk.Bindings) != 1 || relUnk.Bindings[0].Truth != query.Unknown || relUnk.Bindings[0].Decisive == nil || relUnk.Bindings[0].Decisive.Op != "unknown_reaches" {
		t.Fatalf("test_related_unknown: want 1 Unknown binding caused by unknown_reaches, err=%v bindings=%+v", err, relUnk.Bindings)
	}
	unrelUnk, err := engine.ExplainRule(negPlan, engine.Options{}, "RL_NEG_CHECK", "test_neg.py::test_unrelated_unknown")
	if err != nil || len(unrelUnk.Bindings) != 1 || unrelUnk.Bindings[0].Truth != query.True {
		t.Fatalf("test_unrelated_unknown: want 1 True binding (unrelated unknown must not suppress check), err=%v bindings=%+v", err, unrelUnk.Bindings)
	}
}
