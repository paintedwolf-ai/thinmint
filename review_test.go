package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func readProbePlan(t *testing.T) *query.Plan {
	t.Helper()
	p, err := query.Compile([]query.Source{{Name: "read-probe.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XTextCheck
  title: Text check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      fact: [check_operator, item, contains]
  witness: source_span
  risk: Probe only
  advice: Probe only
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	return p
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

// Two tests of one name are told apart, so only the one that changed is selected.
func TestDuplicateNamesKeepDistinctDependencyEdges(t *testing.T) {
	const suite = "from prod import text\n\ndef test_dup():\n    assert 'ready' in text()\n\ndef test_dup():\n    assert 2 == 2\n"
	const prod = "def text(n=1):\n    return 'ready' * n\n"
	for name, c := range map[string]struct {
		suite, prod string
		lines       []int // of the tests that are selected
	}{
		"neither changes":      {suite, prod + "\ndef other():\n    pass\n", nil},
		"the first changes":    {strings.Replace(suite, "'ready' in", "'read' in", 1), prod, []int{3}},
		"the second changes":   {strings.Replace(suite, "2 == 2", "2 == 3", 1), prod, []int{6}},
		"what the first calls": {suite, "def text(n=1):\n    if n > 3:\n        raise ValueError(n)\n    return 'ready' * n\n", []int{3}},
	} {
		t.Run(name, func(t *testing.T) {
			scanRevisions(t, map[string]string{"test_cases.py": suite, "prod.py": prod}, map[string]string{"test_cases.py": c.suite, "prod.py": c.prod})
			r, err := engine.Scan(readProbePlan(t), engine.Options{Base: "HEAD", Severity: "low", Diagnostics: true})
			if err != nil {
				t.Fatal(err)
			}
			var lines []int
			for _, d := range r.Diagnostics {
				lines = append(lines, d.Declaration.Line)
			}
			if !slices.Equal(lines, c.lines) || r.Run.Tests != len(c.lines) {
				t.Fatalf("tests at lines %v are selected, want %v", lines, c.lines)
			}
		})
	}
}
