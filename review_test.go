package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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
	unrelatedLoop := `import sys
def test_items():
    rows = sys.argv[1:]
    other = 1
    if len(rows) == 0:
        return
    for item in rows:
        assert other == 1
`
	files := map[string]string{
		"test_a.py":              code,
		"test_b.py":              code,
		"test_ctrl.py":           examplesByName["py_control"],
		"test_unk.py":            examplesByName["py_unknown"],
		"test_unrelated_loop.py": unrelatedLoop,
	}
	scanRevisions(t, files, files)
	opts := engine.Options{Severity: "low", Workers: 1}
	shown, err := engine.Scan(p, opts)
	if err != nil {
		t.Fatalf("claim policy scan error: %v", err)
	}
	if len(shown.Groups) != 2 || len(shown.Groups[0].Findings) == 0 || shown.Groups[0].Findings[0].Rule.Claim != "admits" {
		t.Fatalf("claim policy: %+v", shown)
	}
	if shown.Groups[0].Findings[0].Span.Line != 4 {
		t.Fatalf("expected finding at line 4, got %+v", shown.Groups[0].Findings[0].Span)
	}
	unrelatedOrigExplain, err := engine.ExplainRule(p, opts, "Study01", "test_unrelated_loop.py::test_items")
	if err != nil {
		t.Fatalf("ExplainRule(Study01, test_unrelated_loop.py::test_items): %v", err)
	}
	if len(unrelatedOrigExplain.Bindings) == 0 {
		t.Fatal("expected modeled path bindings on unrelated-loop control")
	}
	sawFeasibleNegative := false
	for _, b := range unrelatedOrigExplain.Bindings {
		if b.Truth == query.True || b.Truth == query.Unknown {
			t.Fatalf("unrelated-loop control must clear with False (not True/Unknown) under original helper: %+v", b)
		}
		if b.Truth == query.False {
			sawFeasibleNegative = true
		}
	}
	if !sawFeasibleNegative {
		t.Fatalf("unrelated-loop control did not produce a feasible False binding: %+v", unrelatedOrigExplain.Bindings)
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
	if err != nil {
		t.Fatalf("limited scan error: %v", err)
	}
	if !reflect.DeepEqual(limited.Groups, a.Groups[:1]) || limited.Run.Tests != 5 {
		t.Fatalf("partial group or incorrect declaration count: %+v", limited)
	}
	opts.Limit = 1
	opts.Explain = a.Groups[1].Findings[0].ID
	explainedLimited, err := engine.Scan(p, opts)
	if err != nil {
		t.Fatalf("limited explain scan error: %v", err)
	}
	if len(explainedLimited.Groups) != 1 || explainedLimited.Groups[0].ID != a.Groups[1].ID ||
		len(explainedLimited.Groups[0].Findings) != 1 || explainedLimited.Groups[0].Findings[0].ID != a.Groups[1].Findings[0].ID {
		t.Fatalf("explain must filter before limit=1: got=%+v wantGroup=%s wantFinding=%s",
			explainedLimited, a.Groups[1].ID, a.Groups[1].Findings[0].ID)
	}
	opts.Limit = 0
	explained, err := engine.Scan(p, opts)
	if err != nil {
		t.Fatalf("explanation scan error: %v", err)
	}
	if len(explained.Groups) != 1 || explained.Groups[0].ID != a.Groups[1].ID {
		t.Fatalf("explanation: %+v", explained)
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
	refactoredExplained, err := engine.Scan(other, opts)
	if err != nil {
		t.Fatalf("refactored explained scan error: %v", err)
	}
	if len(refactoredExplained.Groups) != 1 ||
		refactoredExplained.Groups[0].ID != a.Groups[1].ID ||
		len(refactoredExplained.Groups[0].Findings) != 1 ||
		refactoredExplained.Groups[0].Findings[0].ID != a.Groups[1].Findings[0].ID {
		t.Fatalf("stable finding ID should survive predicate refactor for same rule and binding: got=%+v wantGroup=%s wantFinding=%s",
			refactoredExplained, a.Groups[1].ID, a.Groups[1].Findings[0].ID)
	}
	opts.Explain = ""
	changed, err := engine.Scan(other, opts)
	if err != nil {
		t.Fatalf("changed helper scan error: %v", err)
	}
	if len(changed.Groups) != len(a.Groups)+1 {
		t.Fatalf("changed helper selected %d groups, want %d (including unrelated-loop case): groups=%+v", len(changed.Groups), len(a.Groups)+1, changed)
	}
	changedByPath := map[string]*engine.Group{}
	for _, g := range changed.Groups {
		changedByPath[g.Declaration.Path] = g
	}
	for i, wantGroup := range a.Groups {
		gotGroup, ok := changedByPath[wantGroup.Declaration.Path]
		if !ok {
			t.Fatalf("changed helper missing original group[%d] path %s", i, wantGroup.Declaration.Path)
		}
		if len(gotGroup.Findings) != len(wantGroup.Findings) || len(gotGroup.Findings) == 0 ||
			gotGroup.ID != wantGroup.ID || gotGroup.Findings[0].ID != wantGroup.Findings[0].ID {
			t.Fatalf("changed helper group[%d] mismatch: got=(id=%s path=%s findings=%d) want=(id=%s path=%s findings=%d)",
				i, gotGroup.ID, gotGroup.Declaration.Path, len(gotGroup.Findings),
				wantGroup.ID, wantGroup.Declaration.Path, len(wantGroup.Findings))
		}
	}
	if _, ok := changedByPath["test_unrelated_loop.py"]; !ok {
		t.Fatalf("replacement helper must match test_unrelated_loop.py (differing from original helper), got %+v", changed.Groups)
	}
	unrelatedChangedExplain, err := engine.ExplainRule(other, opts, "Study01", "test_unrelated_loop.py::test_items")
	if err != nil {
		t.Fatalf("ExplainRule(other, Study01, test_unrelated_loop.py::test_items): %v", err)
	}
	sawTrue := false
	for _, b := range unrelatedChangedExplain.Bindings {
		if b.Truth == query.True {
			sawTrue = true
		}
	}
	if !sawTrue {
		t.Fatalf("replacement helper should produce True binding for test_unrelated_loop.py, got %+v", unrelatedChangedExplain.Bindings)
	}
	opts.Limit = 1
	changedLimited, err := engine.Scan(other, opts)
	if err != nil {
		t.Fatalf("changed helper limited scan error: %v", err)
	}
	if !reflect.DeepEqual(changedLimited.Groups, changed.Groups[:1]) || changedLimited.Run.Tests != 5 {
		t.Fatalf("changed helper display limit mismatch: got=%+v", changedLimited)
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
	base := map[string]string{
		"test_cases.py": "from helper import load\n\nclass TestA:\n    def test_dup(self):\n        assert 'ready' in load()\n\nclass TestB:\n    def test_dup(self):\n        assert 2 == 2\n",
		"helper.py":     "def load():\n    return 'ready'\n",
	}
	working := map[string]string{
		"test_cases.py": base["test_cases.py"],
		"helper.py":     "def load():\n    return 'changed'\n",
	}
	scanRevisions(t, base, working)
	p := readProbePlan(t)
	r, err := engine.Scan(p, engine.Options{Base: "HEAD", Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Declaration.Line != 4 {
		t.Fatalf("wrong impacted declarations: %+v", r.Diagnostics)
	}
}

func TestTextFindingComparison(t *testing.T) {
	const check = "    assert True\n"
	const base = "def test_repeat():\n" + check
	repo := newIdentityRepo(t, map[string]string{"test_compare.py": base})
	repo.replace(map[string]string{"test_compare.py": base + check})
	r := repo.scan(engine.Options{Base: "HEAD"})
	block := r.GateFindings(true)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 2 || len(block) != 1 {
		t.Fatalf("expected one existing and one blocking finding: %+v", r.Groups)
	}
	g := r.Groups[0]
	// Present the two real IDs under one explanation in both orders.
	a, b := &g.Findings[0], &g.Findings[1]
	a.Binding, b.Binding = "shared", "shared"
	if len(g.Reviews()) != 1 {
		t.Fatal("expected grouped evidence")
	}
	for _, mode := range []struct{ unknown, incomplete bool }{{}, {true, false}, {false, true}} {
		g.AmbiguousBase, g.Incomplete = mode.unknown, mode.incomplete
		blocking := !mode.unknown && !mode.incomplete
		for range 2 {
			var out strings.Builder
			if err := writeText(&out, r, false, map[string]bool{block[0].ID: blocking}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), " · incomplete]") != mode.incomplete {
				t.Errorf("wrong declaration status: %s", out.String())
			}
			rows := map[string]string{}
			for line := range strings.SplitSeq(out.String(), "\n") {
				if prefix, id, ok := strings.Cut(line, " · id "); ok {
					if rows[id] != "" {
						t.Errorf("duplicate finding %s", id)
					}
					rows[id] = prefix
				}
			}
			for _, f := range g.Findings {
				newID := f.ID == block[0].ID
				want := " · existing"
				if mode.unknown {
					want = " · base unknown"
				} else if newID {
					want = " · new"
				}
				if row := rows[f.ID]; !strings.Contains(row, want) || strings.Contains(row, "(gate)") != (newID && blocking) {
					t.Errorf("wrong comparison or gate for %s: want %s in %s", f.ID, want, out.String())
				}
			}
			*a, *b = *b, *a
		}
	}
}
