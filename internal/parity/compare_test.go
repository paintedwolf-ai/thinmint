package parity

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func makeReport(line int, ids ...string) *engine.Report {
	var findings []engine.Finding
	for _, id := range ids {
		findings = append(findings, engine.Finding{
			ID:      id,
			Rule:    query.Rule{ID: "T621", Severity: "medium"},
			Span:    graph.Span{Path: "a_test.go", Line: line},
			Witness: &engine.Witness{Type: "feasible_path", Value: "empty"},
		})
	}
	return &engine.Report{
		Groups: []*engine.Group{{
			Test:        "TestA",
			Language:    "go",
			Declaration: graph.Span{Path: "a_test.go", Line: line},
			Findings:    findings,
		}},
	}
}

func TestCompareIdenticalAndLineMove(t *testing.T) {
	before := makeReport(10, "id-1")
	moved := makeReport(42, "id-1")

	diff, err := Compare(before, moved)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.Empty() {
		t.Fatalf("expected empty diff for line-only move, got %+v", diff)
	}
}

func TestCompareAddedAndLost(t *testing.T) {
	before := makeReport(10, "id-1", "id-2")
	after := makeReport(10, "id-2", "id-3")

	diff, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Added) != 1 || diff.Added[0].ID != "id-3" {
		t.Fatalf("added = %+v, want [id-3]", diff.Added)
	}
	if len(diff.Lost) != 1 || diff.Lost[0].ID != "id-1" {
		t.Fatalf("lost = %+v, want [id-1]", diff.Lost)
	}
}

func TestCompareRejectsNilReport(t *testing.T) {
	if _, err := Compare(nil, makeReport(1, "id-1")); err == nil {
		t.Fatal("expected error for nil report")
	}
}

func TestSampleEveryN(t *testing.T) {
	entries := []Entry{
		{ID: "1", RuleID: "T621", Surface: "go"},
		{ID: "2", RuleID: "T621", Surface: "go"},
		{ID: "3", RuleID: "T621", Surface: "go"},
		{ID: "4", RuleID: "T621", Surface: "go"},
	}
	got := SampleEveryN(entries, 2)
	if len(got) != 2 || got[0].ID != "1" || got[1].ID != "3" {
		t.Fatalf("SampleEveryN(2) = %+v, want IDs 1 and 3", got)
	}
}
