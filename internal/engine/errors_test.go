package engine

import (
	"errors"
	"slices"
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
	if !slices.Equal(run.Errors, want) || len(run.Warnings) != len(want) {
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
			if err := newReport("").analyzeFiles(&query.Plan{}, Options{Workers: 1}, current, old); err != nil {
				t.Fatal(err)
			}
			if calls != tc.want {
				t.Fatalf("lowered %d files, want %d", calls, tc.want)
			}
		})
	}
}
