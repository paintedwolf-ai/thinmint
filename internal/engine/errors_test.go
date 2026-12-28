package engine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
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
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit", "-qm", "base"},
	} {
		if _, err := git(args[0], args[1:]...); err != nil {
			t.Fatal(err)
		}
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

func TestIdenticalCoverageStopsAtReadableOwner(t *testing.T) {
	s := &snapshot{named: newSelection([]string{"suite", "suite/one.py", "suite/two.py"}, nil, nil), parsing: map[string]parseCoverage{}}
	s.named.coverage["suite"].read = []string{"suite/one.py", "suite/two.py", "suite/three.py"}
	s.named.coverage["suite/one.py"].read = []string{"suite/one.py"}
	s.named.coverage["suite/two.py"].read = []string{"suite/two.py"}
	var calls []string
	s.lower = func(path string) ([]*graph.Test, error) {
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
