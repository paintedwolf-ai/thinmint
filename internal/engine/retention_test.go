package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFullFileChargesEvidenceAndVisits(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	const path = "test_x.py"
	tests := revision(1, "")
	f := fullScan{Report: newReport(plan.Digest), order: newCaseOrder(), visits: 1, live: &graphlower.Retention{Path: path, Limit: graph.FileLimit}}
	block := func(i int) error {
		rows := tests[i : i+1]
		return f.evaluateBlock(plan, Options{Diagnostics: true}, []graphlower.DeclarationRows{{Index: i, Tests: rows}}, rows)
	}
	if err := block(0); err != nil || f.visits != 0 {
		t.Fatalf("one operation: %d, %v", f.visits, err)
	}
	var stop *graphlower.FileRefusal
	if err := block(1); !errors.As(err, &stop) || stop.Path != path || stop.Limit != uint64(maxFileVisits) || stop.Unit != "visits" || stop.Reservation != 0 || stop.FirstDefect != "" {
		t.Fatalf("new block reset visits: %v", err)
	}
	row := &f.slots[0][0]
	if len(row.group.Findings) != 1 || row.diagnostic == nil || row.group.trace == nil {
		t.Fatal("missing report evidence")
	}
	before := row.retained()
	trace := row.group.trace
	trace.Observations = append(trace.Observations, OperationObservation{Check: &graph.Span{}})
	if row.retained() <= before {
		t.Fatal("additional check site not charged")
	}
}

func TestFullFileRefusalKeepsFirstDefect(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, prior := range []string{"", "broken setup"} {
		tests := revision(1, "in the graph")
		tests[1].Name = "broken\ncase"
		s := snapshot{read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
			if prior != "" {
				live.NoteDefect(prior)
			}
			if err := consume([]graphlower.DeclarationRows{{Tests: tests}}, live); err != nil {
				return nil, err
			}
			return nil, live.Keep(graph.FileLimit)
		}}
		report, _, err := s.fullFile("test_x.py", plan, Options{})
		var stop *graphlower.FileRefusal
		if report != nil || !errors.As(err, &stop) || stop.Limit != graph.FileLimit || strings.ContainsAny(err.Error(), "\r\n") {
			t.Fatalf("partial report or malformed refusal: %v %v", report, err)
		}
		if prior != "" && stop.FirstDefect != prior || prior == "" && !strings.Contains(stop.FirstDefect, tests[1].Name) {
			t.Fatalf("prior %q: got %q", prior, stop.FirstDefect)
		}

		// Through analyzeFiles into Report: partial findings are dropped, the
		// refusal stays in UnanalyzedPaths, and FirstDefect is recorded in
		// Run.Errors so the scan reports Incomplete(false) (exit 2).
		s.selected = map[string]bool{"test_x.py": true}
		r := newReport(plan.Digest)
		if err := r.analyzeFiles(plan, Options{}, &s, nil, fileMoves{}); err != nil {
			t.Fatalf("prior %q analyzeFiles: %v", prior, err)
		}
		if len(r.Groups) != 0 {
			t.Fatalf("prior %q: partial findings leaked: %+v", prior, r.Groups)
		}
		if len(r.Run.UnanalyzedPaths) != 1 || r.Run.UnanalyzedPaths[0].Path != "test_x.py" {
			t.Fatalf("prior %q: UnanalyzedPaths = %+v, want 1 refusal for test_x.py", prior, r.Run.UnanalyzedPaths)
		}
		if len(r.Run.Errors) != 1 || r.Run.Errors[0].Path != "test_x.py" || r.Run.Errors[0].Reason != stop.FirstDefect {
			t.Fatalf("prior %q: Run.Errors = %+v, want 1 error with %q", prior, r.Run.Errors, stop.FirstDefect)
		}
		if !r.Run.Incomplete(false) {
			t.Fatalf("prior %q: expected Run.Incomplete(false)=true (exit 2) when refusal follows defect", prior)
		}
	}

	// Control: a file limit alone without any defect leaves Run.Errors empty
	// and exits 0 without --gate (while still failing --gate).
	limitOnly := snapshot{
		selected: map[string]bool{"test_x.py": true},
		read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
			return nil, live.Keep(graph.FileLimit + 1)
		},
	}
	r := newReport(plan.Digest)
	if err := r.analyzeFiles(plan, Options{}, &limitOnly, nil, fileMoves{}); err != nil {
		t.Fatalf("limitOnly analyzeFiles: %v", err)
	}
	if len(r.Groups) != 0 || len(r.Run.UnanalyzedPaths) != 1 || len(r.Run.Errors) != 0 {
		t.Fatalf("limitOnly: groups=%d unanalyzed=%+v errors=%+v", len(r.Groups), r.Run.UnanalyzedPaths, r.Run.Errors)
	}
	if r.Run.Incomplete(false) || !r.Run.Incomplete(true) {
		t.Fatalf("limitOnly: Incomplete(false)=%v Incomplete(true)=%v, want false/true", r.Run.Incomplete(false), r.Run.Incomplete(true))
	}
}

func TestComparisonRefusalWithDefectRecordsError(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	refusalWithDefect := func(path, defect string) error {
		live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
		live.NoteDefect(defect)
		return live.Keep(graph.FileLimit + 1)
	}

	t.Run("current file lower", func(t *testing.T) {
		current := snapshot{
			digest:   "new",
			selected: map[string]bool{"test_a.py": true},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				return nil, refusalWithDefect(path, "current lower defect")
			},
		}
		old := snapshot{digest: "old", bad: map[string]bool{}, unread: map[string]string{}}
		r := newReport(plan.Digest)
		if err := r.analyzeFiles(plan, Options{}, &current, &old, fileMoves{}); err != nil {
			t.Fatalf("analyzeFiles: %v", err)
		}
		want := []Unanalyzed{{Path: "test_a.py", Reason: "current lower defect"}}
		if !slices.Equal(r.Run.Errors, want) {
			t.Fatalf("Run.Errors = %+v, want %+v", r.Run.Errors, want)
		}
		if !r.Run.Incomplete(false) {
			t.Fatal("expected Incomplete(false)=true")
		}
	})

	t.Run("base file priorTests", func(t *testing.T) {
		current := snapshot{
			digest:   "new",
			selected: map[string]bool{"test_a.py": true},
			files:    map[string]string{"test_a.py": "d-new"},
			tracked:  map[string]bool{"test_a.py": true},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				tests := revision(1, "")[:1]
				tests[0].Path = path
				return tests, nil
			},
		}
		old := snapshot{
			digest:  "old",
			files:   map[string]string{"test_a.py": "d-old"},
			tracked: map[string]bool{"test_a.py": true},
			bad:     map[string]bool{},
			unread:  map[string]string{},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				return nil, refusalWithDefect(path, "base priorTests defect")
			},
		}
		r := newReport(plan.Digest)
		if err := r.analyzeFiles(plan, Options{}, &current, &old, fileMoves{}); err != nil {
			t.Fatalf("analyzeFiles: %v", err)
		}
		want := []Unanalyzed{{Path: "test_a.py", Reason: inBase + "base priorTests defect"}}
		if !slices.Equal(r.Run.Errors, want) {
			t.Fatalf("Run.Errors = %+v, want %+v", r.Run.Errors, want)
		}
		if !r.Run.Incomplete(false) {
			t.Fatal("expected Incomplete(false)=true")
		}
	})

	t.Run("removed base file priorCandidates deduplicated across changed family files", func(t *testing.T) {
		current := snapshot{
			digest:   "new",
			selected: map[string]bool{"test_a.py": true, "test_b.py": true},
			files:    map[string]string{"test_a.py": "d-a", "test_b.py": "d-b"},
			tracked:  map[string]bool{"test_a.py": true, "test_b.py": true},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				tests := revision(1, "")[:1]
				tests[0].Path = path
				tests[0].Name = "added_" + path
				return tests, nil
			},
		}
		old := snapshot{
			digest:  "old",
			files:   map[string]string{"test_removed.py": "d-removed"},
			tracked: map[string]bool{"test_removed.py": true},
			bad:     map[string]bool{},
			unread:  map[string]string{},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				if path == "test_removed.py" {
					return nil, refusalWithDefect(path, "removed base defect")
				}
				return nil, nil
			},
		}
		r := newReport(plan.Digest)
		if err := r.analyzeFiles(plan, Options{}, &current, &old, fileMoves{}); err != nil {
			t.Fatalf("analyzeFiles: %v", err)
		}
		want := []Unanalyzed{{Path: "test_removed.py", Reason: inBase + "removed base defect"}}
		if !slices.Equal(r.Run.Errors, want) {
			t.Fatalf("Run.Errors = %+v, want %+v", r.Run.Errors, want)
		}
		if !r.Run.Incomplete(false) {
			t.Fatal("expected Incomplete(false)=true")
		}
	})

	t.Run("identical inputs coverIdentical", func(t *testing.T) {
		sel := newSelection([]string{"test_a.py"}, nil, nil)
		sel.coverage["test_a.py"].read = []string{"test_a.py"}
		current := snapshot{
			digest:  "same",
			named:   sel,
			parsing: map[string]parseCoverage{},
			read: func(path string, _ graphlower.Consumer) ([]*graph.Test, error) {
				return nil, refusalWithDefect(path, "identical cover defect")
			},
		}
		old := snapshot{digest: "same"}
		r := newReport(plan.Digest)
		if err := r.analyzeFiles(plan, Options{}, &current, &old, fileMoves{}); err != nil {
			t.Fatalf("analyzeFiles: %v", err)
		}
		want := []Unanalyzed{{Path: "test_a.py", Reason: "identical cover defect"}}
		if !slices.Equal(r.Run.Errors, want) {
			t.Fatalf("Run.Errors = %+v, want %+v", r.Run.Errors, want)
		}
		if !r.Run.Incomplete(false) {
			t.Fatal("expected Incomplete(false)=true")
		}
	})
}
