package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"unicode"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func trackedReadProbePlan(t *testing.T) *query.Plan {
	t.Helper()
	p, err := query.Compile([]query.Source{{Name: "tracked-read.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XTrackedRead
  title: Tracked read check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - any:
        - fact: [check_operator, item, contains]
        - fact: [check_operator, item, pattern]
      - fact: [tracked_read, item.subject]
  witness: source_span
  risk: Tracked read probe
  advice: Probe only
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReviewMembershipAndAmbiguousDeclarations(t *testing.T) {
	files := map[string]string{
		"test_read.py": "def test_read():\n    assert 'ready' in Path('notes.md').read_text()\n",
		"same.test.js": "test('duplicate',()=>expect(1).toBe(1)); test('duplicate',()=>expect(2).toBe(2));",
	}
	scanRevisions(t, files, map[string]string{"notes.md": "ready"})
	p := trackedReadProbePlan(t)
	r, err := engine.Scan(p, engine.Options{Base: "HEAD", Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 1 || len(r.Groups) != 1 || !hasRule(r, "XTrackedRead") {
		t.Fatalf("expected only the newly tracked read, got %+v %+v", r.Run, r.Groups)
	}
	before, err := engine.Scan(p, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("notes.md"); err != nil {
		t.Fatal(err)
	}
	// A tracked read depends on index membership, even if absent from disk.
	after, err := engine.Scan(p, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Groups, after.Groups) {
		t.Error("read evidence should use the index only")
	}
}

func TestExternalRuleIdentityAndReview(t *testing.T) {
	dir, err := filepath.Abs("examples/early-return")
	if err != nil {
		t.Fatal(err)
	}
	p, err := compile(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	exReport, err := engine.TestRuleExamples(p, engine.Options{Workers: 1})
	if err != nil {
		t.Fatalf("TestRuleExamples(%s): %v", dir, err)
	}
	if exReport.Total != 3 || exReport.Passed != 3 || len(exReport.Failures) != 0 {
		t.Fatalf("external rule examples failed: %+v", exReport)
	}
	examplesByName := map[string]string{}
	for _, r := range p.Rules {
		if r.ID != "Study01" {
			continue
		}
		for _, ex := range r.Examples {
			if body, ok := ex.Files["test_items.py"]; ok {
				examplesByName[ex.Name] = body
			}
		}
	}
	for _, name := range []string{"py_match", "py_control", "py_unknown"} {
		if examplesByName[name] == "" {
			t.Fatalf("Study01 missing example %q", name)
		}
	}
	code := examplesByName["py_match"]
	files := map[string]string{
		"test_a.py":    code,
		"test_b.py":    code,
		"test_ctrl.py": examplesByName["py_control"],
		"test_unk.py":  examplesByName["py_unknown"],
	}
	scanRevisions(t, files, files)
	opts := engine.Options{Severity: "low", Workers: 1}
	shown, err := engine.Scan(p, opts)
	if err != nil || len(shown.Groups) != 2 || shown.Groups[0].Findings[0].Rule.Claim != "admits" {
		t.Fatalf("claim policy: %v %+v", err, shown)
	}
	if shown.Groups[0].Findings[0].Span.Line != 3 {
		t.Fatalf("expected finding at line 3, got %+v", shown.Groups[0].Findings[0].Span)
	}
	ctrlExplain, err := engine.ExplainRule(p, opts, "Study01", "test_ctrl.py::test_items")
	if err != nil {
		t.Fatalf("ExplainRule(Study01, test_ctrl.py::test_items): %v", err)
	}
	if len(ctrlExplain.Bindings) == 0 {
		t.Fatal("expected modeled path bindings on control")
	}
	for _, b := range ctrlExplain.Bindings {
		if b.Truth != query.False {
			t.Fatalf("control path should clear with False binding (no early return), got %+v", b)
		}
		sawNoEarlyReturn := false
		for _, st := range b.Steps {
			if st.Op == "path.early_return" && st.Truth == query.False {
				sawNoEarlyReturn = true
				break
			}
		}
		if !sawNoEarlyReturn {
			t.Fatalf("control path did not clear via path.early_return=false: %+v", b.Steps)
		}
	}
	unkExplain, err := engine.ExplainRule(p, opts, "Study01", "test_unk.py::test_items")
	if err != nil {
		t.Fatalf("ExplainRule(Study01, test_unk.py::test_items): %v", err)
	}
	sawUnknown := false
	for _, b := range unkExplain.Bindings {
		if b.Truth == query.True {
			t.Fatalf("unresolved helper variant must not match: %+v", b)
		}
		if b.Truth == query.Unknown {
			sawUnknown = true
		}
	}
	if !sawUnknown {
		t.Fatalf("unresolved helper variant should retain an Unknown path binding, got %+v", unkExplain.Bindings)
	}
	opts.Rules = []string{"Study01"}
	a, err := engine.Scan(p, opts)
	if err != nil || len(a.Groups) != 2 {
		t.Fatalf("explicit rule: %v %+v", err, a)
	}
	opts.Workers = 6
	b, err := engine.Scan(p, opts)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("parallel result changed: %v", err)
	}
	opts.Limit = 1
	limited, err := engine.Scan(p, opts)
	if err != nil || !reflect.DeepEqual(limited.Groups, a.Groups[:1]) || limited.Run.Tests != 4 {
		t.Fatalf("partial group or incorrect declaration count: %v %+v", err, limited)
	}
	opts.Explain = a.Groups[1].Findings[0].ID
	explained, err := engine.Scan(p, opts)
	if err != nil || len(explained.Groups) != 1 || explained.Groups[0].ID != a.Groups[1].ID {
		t.Fatalf("explanation: %v %+v", err, explained)
	}
	// Change the predicate while keeping the same selected path and rule ID.
	dst := t.TempDir()
	rule, err := os.ReadFile(filepath.Join(dir, "rule.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dst, "rule.yaml"), rule, 0600); err != nil {
		t.Fatal(err)
	}
	helper, err := os.ReadFile(filepath.Join(dir, "helper.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mod struct {
		Schema     string           `json:"schema"`
		Predicates []map[string]any `json:"predicates"`
	}
	if err = json.Unmarshal(helper, &mod); err != nil {
		t.Fatal(err)
	}
	mod.Predicates[0]["where"] = map[string]any{"fact": []string{"same", "subject", "subject"}}
	helper, err = json.Marshal(mod)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dst, "helper.json"), helper, 0600); err != nil {
		t.Fatal(err)
	}
	other, err := compile(dst, false)
	if err != nil {
		t.Fatal(err)
	}
	if explained, err := engine.Scan(other, opts); err != nil || len(explained.Groups) != 1 {
		t.Fatalf("stable finding ID should survive predicate refactor for same rule and binding: %v", err)
	}
	opts.Explain = ""
	if changed, err := engine.Scan(other, opts); err != nil || len(changed.Groups) != 1 {
		t.Fatalf("changed helper did not select the original path: %v", err)
	}
}

func TestTerminalBoundariesAndRemovedFlags(t *testing.T) {
	for _, args := range [][]string{{"scan", "--at", "HEAD"}, {"scan", "--redact"}} {
		if err := run(args); err == nil {
			t.Errorf("expected error for removed flag in %v", args)
		}
	}
	for _, r := range terminal("שלום\x1b]8;;url\a\n\r\t\u202e\u009b") {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			t.Fatalf("unsafe terminal code point %U", r)
		}
	}
}

func TestDuplicateNamesKeepDistinctDependencyEdges(t *testing.T) {
	files := map[string]string{
		"test_cases.py": "def test_dup():\n    assert 'ready' in Path('notes.md').read_text()\n\ndef test_dup():\n    assert 2 == 2\n",
		"notes.md":      "ready",
	}
	scanRevisions(t, files, files)
	if err := exec.Command("git", "rm", "-q", "--", "notes.md").Run(); err != nil {
		t.Fatal(err)
	}
	p := trackedReadProbePlan(t)
	r, err := engine.Scan(p, engine.Options{Base: "HEAD", Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Declaration.Line != 1 || hasRule(r, "XTrackedRead") {
		t.Fatalf("wrong impacted declarations: %+v", r.Diagnostics)
	}
}
