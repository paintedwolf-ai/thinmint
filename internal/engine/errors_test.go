package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestRecordErrors(t *testing.T) {
	failing := func(files map[string]error) *snapshot {
		return &snapshot{failed: func() map[string]error { return files }}
	}
	var run Run
	run.recordErrors(failing(map[string]error{"b.py": errors.New("two"), "a.py": errors.New("one")}), failing(map[string]error{"a.py": errors.New("old")}))
	want := []Unanalyzed{{"a.py", "one"}, {"b.py", "two"}, {"a.py", "in the base revision: old"}}
	if !slices.Equal(run.Errors, want) || len(run.Warnings) != 0 || !run.Incomplete(false) || !run.Incomplete(true) {
		t.Errorf("errors %v, warnings %v", run.Errors, run.Warnings)
	}
	run = Run{}
	run.recordErrors(failing(nil), nil)
	if len(run.Errors)+len(run.Warnings) != 0 {
		t.Errorf("a scan without a failure reports %v %v", run.Errors, run.Warnings)
	}
}

// Equal bytes can skip all lowering only if both revisions were read.
func TestRevisionLoweringInputs(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		unread              bool
		want                int
	}{
		{"identical", "a", "a", false, 0},
		{"changed", "a", "b", false, 1},
		{"unread", "a", "a", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			current := &snapshot{digest: tc.after, selected: map[string]bool{"test_case.py": true}}
			current.read = func(_ string, _ func([]graphlower.DeclarationRows)) ([]*graph.Test, error) {
				calls++
				return nil, nil
			}
			old := &snapshot{digest: tc.before}
			if tc.unread {
				old.bad = map[string]bool{"conftest.py": true}
			}
			if err := newReport("").analyzeFiles(&query.Plan{}, Options{Workers: 1}, current, old, matchFiles(old, current)); err != nil {
				t.Fatal(err)
			}
			if calls != tc.want {
				t.Fatalf("lowered %d files, want %d", calls, tc.want)
			}
		})
	}
}

// Inspection has no place for partial results. A scan can still show the
// readable test while identifying a failed support file on either side.
func TestFailedSupportFile(t *testing.T) {
	set, breakSetupModule := recoveryTables(t)
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	const file, support = "test_value.py", "test_support.py"
	const target = file + "::test_value"
	if err := os.WriteFile(file, []byte("def test_value(): assert True\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(support, []byte("def setup_module(): pass\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", file, support},
		{"commit", "-qm", "base"},
	} {
		testgit.Run(t, dir, args...)
	}
	o := Options{Frameworks: set, Workers: 2, Paths: []string{file}, Severity: "low"}
	if facts, err := InspectFacts(o, target, "Test", ""); err != nil || facts == nil {
		t.Fatalf("facts unavailable with working tables: %v", err)
	}
	if why, err := ExplainRule(plan, o, "XCall", target); err != nil || why == nil {
		t.Fatalf("explanation unavailable with working tables: %v", err)
	}

	breakSetupModule()
	if facts, err := InspectFacts(o, target, "Test", ""); err == nil || facts != nil || !strings.Contains(err.Error(), support) {
		t.Errorf("facts returned %t, error %v", facts != nil, err)
	}
	if why, err := ExplainRule(plan, o, "XCall", target); err == nil || why != nil || !strings.Contains(err.Error(), support) {
		t.Errorf("explanation returned %t, error %v", why != nil, err)
	}
	report, err := Scan(plan, o)
	if err != nil || report.Run.Tests != 1 || len(report.Run.Errors) != 1 || report.Run.Errors[0].Path != support {
		t.Fatalf("current scan: %v, %v", report, err)
	}

	if err := os.WriteFile(support, []byte("def helper(): pass\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o.Base = "HEAD"
	report, err = Scan(plan, o)
	if err != nil || len(report.Run.Errors) != 1 || report.Run.Errors[0].Path != support || !strings.HasPrefix(report.Run.Errors[0].Reason, inBase) {
		t.Fatalf("comparison: %v, %v", report, err)
	}
}

func compileBuiltinPlan(t *testing.T) *query.Plan {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var sources []query.Source
	for _, sub := range []string{"predicates", "rules"} {
		entries, err := os.ReadDir(filepath.Join(root, sub))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, sub, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			sources = append(sources, query.Source{Name: sub + "/" + e.Name(), Data: data})
		}
	}
	plan, err := query.Compile(sources, Registry())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestPythonStrictBindingVerdicts(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	fw := frameworks.Builtin()

	for _, tc := range []struct {
		name     string
		file     string
		src      string
		wantT405 bool
	}{
		{"valid_def_kwonly_default", "test_c.py", "def test_c():\n    def f(*, x=\"ok\"): return x\n    s = f()\n    assert s.startswith(\"\")\n", true},
		{"valid_def_varargs_kwonly", "test_c.py", "def test_c():\n    def f(*args, x=\"ok\"): return x\n    s = f(2)\n    assert s.startswith(\"\")\n", true},
		{"valid_def_posonly_same_kwarg", "test_c.py", "def test_c():\n    def f(x, /, **kw): return x\n    s = f(\"ok\", x=\"other\")\n    assert s.startswith(\"\")\n", true},
		{"valid_bound_receiver", "test_c.py", "class TestC:\n    def m(self, *, x=\"ok\"): return x\n    def test_c(self):\n        assert \"\" in self.m()\n", true},
		{"valid_bound_receiver_posonly_self_kwargs", "test_c.py", "class TestC:\n    def m(self, /, **kw): return \"ok\"\n    def test_c(self):\n        assert \"\" in self.m(self=self)\n", true},
		{"valid_bound_receiver_kwargs_control", "test_c.py", "class TestC:\n    def m(self, **kw): return \"ok\"\n    def test_c(self):\n        assert \"\" in self.m(other=1)\n", true},
		{"valid_pos_plus_map_spread", "test_c.py", "def test_c(kw):\n    def f(a, **rest): return a\n    s = f(\"ok\", **kw)\n    assert s.startswith(\"\")\n", true},
		{"invalid_def_kwonly_surplus", "test_c.py", "def test_c():\n    def f(*, x=\"ok\"): return x\n    s = f(2)\n    assert s.startswith(\"\")\n", false},
		{"invalid_lambda_kwonly_surplus", "test_c.py", "def test_c():\n    f = lambda *, x=\"ok\": x\n    s = f(2)\n    assert s.startswith(\"\")\n", false},
		{"invalid_def_surplus_plus_kw", "test_c.py", "def test_c():\n    def f(*, x=\"ok\"): return x\n    s = f(2, x=\"hi\")\n    assert s.startswith(\"\")\n", false},
		{"invalid_def_unexpected_kwarg", "test_c.py", "def test_c():\n    def f(a=\"ok\"): return a\n    s = f(bogus=2)\n    assert s.startswith(\"\")\n", false},
		{"invalid_def_posonly_as_kwarg", "test_c.py", "def test_c():\n    def f(a=\"ok\", /): return a\n    s = f(a=\"hi\")\n    assert s.startswith(\"\")\n", false},
		{"invalid_def_duplicate_arg", "test_c.py", "def test_c():\n    def f(x, y=\"ok\"): return x\n    s = f(\"a\", x=\"b\")\n    assert s.startswith(\"\")\n", false},
		{"invalid_lambda_duplicate_bool", "test_c.py", "def test_c():\n    f = lambda x, y=False: x\n    assert f(False, x=True)\n", false},
		{"invalid_bound_receiver_surplus", "test_c.py", "class TestC:\n    def m(self, *, x=\"ok\"): return x\n    def test_c(self):\n        assert \"\" in self.m(2)\n", false},
		{"invalid_bound_receiver_duplicate_self_kwargs", "test_c.py", "class TestC:\n    def m(self, **kw): return \"ok\"\n    def test_c(self):\n        assert \"\" in self.m(self=self)\n", false},
		{"invalid_surplus_pos_plus_map_spread", "test_c.py", "def test_c(kw):\n    def f(a=\"ok\", **rest): return a\n    s = f(\"ok\", 2, **kw)\n    assert s.startswith(\"\")\n", false},
		{"ambiguous_bare_list_spread", "test_c.py", "def test_c(xs):\n    def f(*, x=\"ok\"): return x\n    s = f(*xs)\n    assert s.startswith(\"\")\n", false},
		{"permissive_js_surplus", "c.test.js", "import assert from 'node:assert'\ntest('c', () => {\n  function f(a = true) { return a }\n  assert(f(true, 2))\n})\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.src), 0600); err != nil {
				t.Fatal(err)
			}
			testgit.Run(t, dir, "init", "-q")
			testgit.Run(t, dir, "add", tc.file)
			testgit.Run(t, dir, "commit", "-qm", "base")
			t.Chdir(dir)
			rep, err := Scan(plan, Options{Frameworks: fw, Severity: "low", Workers: 1})
			if err != nil {
				t.Fatal(err)
			}
			gotT405 := false
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" {
						gotT405 = true
					}
				}
			}
			if gotT405 != tc.wantT405 {
				t.Errorf("%s: T405=%v, want %v (groups=%d)", tc.name, gotT405, tc.wantT405, len(rep.Groups))
			}
		})
	}
}

func TestPythonMultilineParametrizeIdentityAndPairing(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	fw := frameworks.Builtin()
	makeSrc := func(nl string) string {
		return "import pytest\n\n" +
			"@pytest.mark.parametrize(\"x\", [\"\"\"a" + nl + "b\"\"\"])\n" +
			"def test_always_weak(x):\n" +
			"    assert True\n"
	}
	lfSrc, crlfSrc, escapedSrc := makeSrc("\n"), makeSrc("\r\n"), makeSrc("\\r\\n")
	crlfEditedSrc := crlfSrc + "\r\n@pytest.mark.parametrize(\"y\", [\"\"\"c\r\nd\"\"\"])\r\ndef test_added_weak(y):\r\n    assert True\r\n"

	scan := func(baseBody, workBody string) *Report {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "test_case.py"), []byte(baseBody), 0600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "init", "-q")
		testgit.Run(t, dir, "add", "test_case.py")
		testgit.Run(t, dir, "commit", "-qm", "base")
		t.Chdir(dir)
		opts := Options{Frameworks: fw, Severity: "low", Workers: 1}
		if workBody != "" {
			if err := os.WriteFile(filepath.Join(dir, "test_case.py"), []byte(workBody), 0600); err != nil {
				t.Fatal(err)
			}
			opts.Base = "HEAD"
		}
		rep, err := Scan(plan, opts)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	byTest := func(rep *Report) map[string]*Group {
		out := make(map[string]*Group, len(rep.Groups))
		for _, g := range rep.Groups {
			out[g.Test] = g
		}
		return out
	}

	lf := byTest(scan(lfSrc, ""))
	crlf := byTest(scan(crlfSrc, ""))
	escaped := byTest(scan(escapedSrc, ""))

	gLF, okLF := lf["test_always_weak[0]"]
	gCRLF, okCRLF := crlf["test_always_weak[0]"]
	gEsc, okEsc := escaped["test_always_weak[0]"]
	if !okLF || !okCRLF || !okEsc || len(gLF.Findings) == 0 || len(gCRLF.Findings) == 0 || len(gEsc.Findings) == 0 {
		t.Fatalf("missing findings: lf=%+v crlf=%+v escaped=%+v", gLF, gCRLF, gEsc)
	}
	if gLF.ID != gCRLF.ID || gLF.Findings[0].ID != gCRLF.Findings[0].ID {
		t.Fatalf("LF vs CRLF IDs diverged: lf=(%q,%q) crlf=(%q,%q)",
			gLF.ID, gLF.Findings[0].ID, gCRLF.ID, gCRLF.Findings[0].ID)
	}
	if gEsc.ID == gLF.ID || gEsc.Findings[0].ID == gLF.Findings[0].ID {
		t.Fatalf("explicit escaped CRLF collided with physical LF/CRLF identity: %q", gEsc.ID)
	}

	for dirName, pair := range map[string][2]string{
		"lf_to_crlf": {lfSrc, crlfSrc},
		"crlf_to_lf": {crlfSrc, lfSrc},
	} {
		rep := scan(pair[0], pair[1])
		if rep.Run.Base == "" || len(rep.Run.Errors) != 0 || len(rep.Run.Warnings) != 0 {
			t.Fatalf("%s did not produce a clean comparison: base=%q errs=%v warns=%v",
				dirName, rep.Run.Base, rep.Run.Errors, rep.Run.Warnings)
		}
		for _, g := range rep.Groups {
			if g.Change != "" {
				t.Errorf("%s reported unchanged %s with change=%q (group=%q)", dirName, g.Test, g.Change, g.ID)
			}
			if g.Test == "test_always_weak[0]" && g.ID != gLF.ID {
				t.Errorf("%s group ID = %q, want %q", dirName, g.ID, gLF.ID)
			}
		}
	}

	edited := scan(lfSrc, crlfEditedSrc)
	if edited.Run.Base == "" || len(edited.Run.Errors) != 0 || len(edited.Run.Warnings) != 0 {
		t.Fatalf("edited comparison incomplete: base=%q errs=%v warns=%v",
			edited.Run.Base, edited.Run.Errors, edited.Run.Warnings)
	}
	editedByTest := byTest(edited)
	if g, ok := editedByTest["test_always_weak[0]"]; ok && g.Change != "" {
		t.Errorf("edited comparison marked unchanged test_always_weak[0] as change=%q", g.Change)
	}
	if g, ok := editedByTest["test_added_weak[0]"]; !ok || g.Change != "added" {
		t.Fatalf("edited comparison did not report added test_added_weak[0]: %+v", g)
	}
}

func TestIdenticalCoverageStopsAtReadableOwner(t *testing.T) {
	s := &snapshot{named: newSelection([]string{"suite", "suite/one.py", "suite/two.py"}, nil, nil), parsing: map[string]parseCoverage{}}
	s.named.coverage["suite"].read = []string{"suite/one.py", "suite/two.py", "suite/three.py"}
	s.named.coverage["suite/one.py"].read = []string{"suite/one.py"}
	s.named.coverage["suite/two.py"].read = []string{"suite/two.py"}
	var calls []string
	s.read = func(path string, _ func([]graphlower.DeclarationRows)) ([]*graph.Test, error) {
		calls = append(calls, path)
		test := &graph.Test{}
		if path == "suite/one.py" {
			test.Lose()
		}
		return []*graph.Test{test}, nil
	}
	if err := s.coverIdentical(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"suite/one.py", "suite/two.py"}) || s.parsing["suite/one.py"] != existingLoss || s.parsing["suite/two.py"] != readable {
		t.Fatalf("calls=%v, coverage=%v", calls, s.parsing)
	}
}
