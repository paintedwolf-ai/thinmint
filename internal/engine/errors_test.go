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
			current.lower = func(string) ([]*graph.Test, error) {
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

func TestPythonMultilineParametrizeIdentityAndPairing(t *testing.T) {
	testgit.IsolateProcess(t)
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

func TestInspectFactsLoopParameterRoles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	const file = "pair_test.go"
	const src = `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestPair(t *testing.T) {
	for k, v := range map[int]int{2: 10} {
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
		})
	}
}
`
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", file},
		{"commit", "-qm", "base"},
	} {
		testgit.Run(t, dir, args...)
	}
	rep, err := InspectFacts(Options{
		Frameworks: frameworks.Builtin(),
		Workers:    1,
		Paths:      []string{file},
	}, file+"::TestPair/child[0]", "Value", "")
	if err != nil {
		t.Fatalf("InspectFacts: %v", err)
	}
	roles := map[string]string{}
	for _, e := range rep.Entities {
		if e.Kind == "Value" {
			roles[e.Label] = e.Role
		}
	}
	if roles["2"] != "parameter" {
		t.Errorf("key value role = %q, want %q (all=%v)", roles["2"], "parameter", roles)
	}
	if roles["10"] != "parameter" {
		t.Errorf("item value role = %q, want %q (all=%v)", roles["10"], "parameter", roles)
	}
	if roles["1"] == "parameter" {
		t.Errorf("non-parameter expected literal got role %q (all=%v)", roles["1"], roles)
	}
}
