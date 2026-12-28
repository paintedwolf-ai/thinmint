package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestDiffFactsUnmatchedIdentitiesDoNotCollide(t *testing.T) {
	t.Parallel()

	// Both sides have an unmatched Operation#0 (distinct signatures) and a shared Check#0
	// referencing their respective Operation#0. Side qualification prevents false collision.
	left := &FactReport{
		Path: "left_test.py",
		Test: "test_a",
		Entities: []EntityFacts{
			{Kind: "Test", Index: 0, Label: "test_a"},
			{Kind: "Operation", Index: 0, Label: "only_left()", Signature: "only_left"},
			{Kind: "Operation", Index: 1, Label: "shared()", Signature: "shared"},
			{
				Kind:      "Check",
				Index:     0,
				Label:     "assert x == 1",
				Signature: "eq:x:1",
				Facts: []FactEntry{
					{Name: "independently_constrains", Arg: "Operation#0", Truth: query.True},
					{Name: "independently_constrains", Arg: "Operation#1", Truth: query.True},
				},
			},
		},
	}
	right := &FactReport{
		Path: "right_test.py",
		Test: "test_b",
		Entities: []EntityFacts{
			{Kind: "Test", Index: 0, Label: "test_b"},
			{Kind: "Operation", Index: 0, Label: "shared()", Signature: "shared"},
			{Kind: "Operation", Index: 1, Label: "only_right()", Signature: "only_right"},
			{
				Kind:      "Check",
				Index:     0,
				Label:     "assert x == 1",
				Signature: "eq:x:1",
				Facts: []FactEntry{
					{Name: "independently_constrains", Arg: "Operation#0", Truth: query.True},
					{Name: "independently_constrains", Arg: "Operation#1", Truth: query.True},
				},
			},
		},
	}

	diffLR := DiffFacts(left, right)
	// Shared operation shifted 1 -> 0 must align and produce no diff for Operation#1.
	for _, row := range diffLR.Diffs {
		if row.EntityKind == "Check" && row.Fact == "independently_constrains" && row.Arg == "Operation#1" {
			t.Errorf("aligned shifted Operation#1->0 produced spurious diff: %+v", row)
		}
	}
	wantLeft := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "left:Operation#0", Left: query.True, Right: TruthAbsent}
	wantRight := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "right:Operation#1", Left: TruthAbsent, Right: query.True}
	if !slices.Contains(diffLR.Diffs, wantLeft) {
		t.Errorf("missing left-qualified unmatched diff %+v in %+v", wantLeft, diffLR.Diffs)
	}
	if !slices.Contains(diffLR.Diffs, wantRight) {
		t.Errorf("missing right-qualified unmatched diff %+v in %+v", wantRight, diffLR.Diffs)
	}

	// Symmetry check: reversing left and right swaps side prefixes and truth directions cleanly.
	diffRL := DiffFacts(right, left)
	wantSymLeft := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "left:Operation#1", Left: query.True, Right: TruthAbsent}
	wantSymRight := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "right:Operation#0", Left: TruthAbsent, Right: query.True}
	if !slices.Contains(diffRL.Diffs, wantSymLeft) {
		t.Errorf("symmetric diff missing %+v in %+v", wantSymLeft, diffRL.Diffs)
	}
	if !slices.Contains(diffRL.Diffs, wantSymRight) {
		t.Errorf("symmetric diff missing %+v in %+v", wantSymRight, diffRL.Diffs)
	}
}

func TestDiffFactsUnknownEntities(t *testing.T) {
	t.Parallel()

	t.Run("unknown-only pair aligns matching unknowns and reports fact diffs", func(t *testing.T) {
		left := &FactReport{
			Path: "a_test.py",
			Test: "test_u",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_u"},
				{
					Kind:      "Unknown",
					Index:     0,
					Label:     "unresolved call helper()",
					Role:      "call",
					Signature: "call:unresolved call helper()",
					Facts: []FactEntry{
						{Name: "unknown_extent", Arg: "call", Truth: query.True},
						{Name: "unknown_hides_check", Truth: query.False},
					},
				},
			},
		}
		right := &FactReport{
			Path: "b_test.py",
			Test: "test_u",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_u"},
				{
					Kind:      "Unknown",
					Index:     0,
					Label:     "unresolved call helper()",
					Role:      "call",
					Signature: "call:unresolved call helper()",
					Facts: []FactEntry{
						{Name: "unknown_extent", Arg: "call", Truth: query.True},
						{Name: "unknown_hides_check", Truth: query.True},
					},
				},
			},
		}
		diff := DiffFacts(left, right)
		alignedUnknown := slices.ContainsFunc(diff.Alignments, func(a EntityAlignment) bool {
			return a.Kind == "Unknown" && a.LeftIndex == 0 && a.RightIndex == 0
		})
		if !alignedUnknown {
			t.Fatalf("expected Unknown#0 alignment, got %+v", diff.Alignments)
		}
		if len(diff.Unmatched) != 0 {
			t.Errorf("expected no unmatched entities, got %+v", diff.Unmatched)
		}
		wantDiff := FactDiffRow{EntityKind: "Unknown", EntityIndex: 0, Fact: "unknown_hides_check", Left: query.False, Right: query.True}
		if !slices.Contains(diff.Diffs, wantDiff) {
			t.Errorf("expected diff %+v, got %+v", wantDiff, diff.Diffs)
		}
	})

	t.Run("one-sided unknown is reported as unmatched with warning", func(t *testing.T) {
		left := &FactReport{
			Path: "a_test.py",
			Test: "test_u",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_u"},
				{Kind: "Unknown", Index: 0, Label: "opaque call", Role: "call", Signature: "call:opaque call"},
			},
		}
		right := &FactReport{
			Path:     "b_test.py",
			Test:     "test_u",
			Entities: []EntityFacts{{Kind: "Test", Index: 0, Label: "test_u"}},
		}
		diff := DiffFacts(left, right)
		wantUnmatched := UnmatchedEntity{Side: "left", Kind: "Unknown", Index: 0, Label: "opaque call"}
		if !slices.Contains(diff.Unmatched, wantUnmatched) {
			t.Fatalf("expected unmatched %+v, got %+v", wantUnmatched, diff.Unmatched)
		}
		if len(diff.Warnings) == 0 {
			t.Fatalf("expected alignment warning for unmatched Unknown, got none")
		}
	})
}
