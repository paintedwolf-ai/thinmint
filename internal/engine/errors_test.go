package engine

import (
	"errors"
	"slices"
	"testing"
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
