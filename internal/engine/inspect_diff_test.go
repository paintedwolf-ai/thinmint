package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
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

func TestInspectFactsDiffFilteredCheckAlignment(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	testgit.Run(t, dir, "init")
	files := map[string]string{
		"prod.py": `def compute(x):
    return x + 1

def setup_a():
    return 10

def setup_b():
    return 20

def extra_left(x):
    return x + 2

def extra_right(x):
    return x + 3
`,
		"test_filtered.py": `from prod import compute, setup_a, setup_b, extra_left, extra_right

def test_shifted_aligned():
    x = compute(1)
    assert x == 2

def test_shifted_aligned_with_setup():
    _ = setup_a()
    x = compute(1)
    assert x == 2

def test_same_index_unmatched_left():
    x = extra_left(1)
    assert x == 3

def test_same_index_unmatched_right():
    x = extra_right(1)
    assert x == 3

def test_choice_left():
    x = compute(1)
    assert len([x]) == 1

def test_choice_right():
    x = compute(1)
    assert x == 2
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	testgit.Run(t, dir, "add", ".")
	t.Chdir(dir)
	opts := Options{Frameworks: frameworks.Builtin(), Workers: 1}

	t.Run("entity Check preserves shifted Operation alignment and omits unrelated kinds", func(t *testing.T) {
		diff, err := InspectFactsDiff(opts, "test_filtered.py::test_shifted_aligned", "test_filtered.py::test_shifted_aligned_with_setup", "Check", "")
		if err != nil {
			t.Fatalf("InspectFactsDiff: %v", err)
		}
		if len(diff.Alignments) != 1 || diff.Alignments[0].Kind != "Check" {
			t.Fatalf("expected only Check alignment, got %+v", diff.Alignments)
		}
		if len(diff.Unmatched) != 0 {
			t.Errorf("expected unrelated unmatched Operation/Value omitted from Check diff, got %+v", diff.Unmatched)
		}
		for _, row := range diff.Diffs {
			if row.EntityKind != "Check" {
				t.Errorf("unrelated non-Check diff leaked: %+v", row)
			}
			if row.Fact == "independently_constrains" && row.Arg == "Operation#0" {
				t.Errorf("aligned shifted Operation#0->1 produced spurious diff: %+v", row)
			}
		}
		wantUnmatchedSetup := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "right:Operation#0", Left: TruthAbsent, Right: query.False}
		if !slices.Contains(diff.Diffs, wantUnmatchedSetup) {
			t.Errorf("expected side-qualified unmatched setup ref %+v, got %+v", wantUnmatchedSetup, diff.Diffs)
		}
		if len(diff.Warnings) != 0 {
			t.Errorf("expected no warnings for aligned Check diff with unrelated shifted/unmatched Operation, got %v", diff.Warnings)
		}
	})

	t.Run("entity Check with and without fact distinguishes same-index unmatched Operations", func(t *testing.T) {
		for _, factFilter := range []string{"", "independently_constrains"} {
			diff, err := InspectFactsDiff(opts, "test_filtered.py::test_same_index_unmatched_left", "test_filtered.py::test_same_index_unmatched_right", "Check", factFilter)
			if err != nil {
				t.Fatalf("InspectFactsDiff(fact=%q): %v", factFilter, err)
			}
			wantL := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "left:Operation#0", Left: query.True, Right: TruthAbsent}
			wantR := FactDiffRow{EntityKind: "Check", EntityIndex: 0, Fact: "independently_constrains", Arg: "right:Operation#0", Left: TruthAbsent, Right: query.True}
			if !slices.Contains(diff.Diffs, wantL) || !slices.Contains(diff.Diffs, wantR) {
				t.Errorf("fact=%q: expected side-qualified unmatched Operation#0 diffs, got %+v", factFilter, diff.Diffs)
			}
			for _, row := range diff.Diffs {
				if row.EntityKind != "Check" {
					t.Errorf("fact=%q: leaked non-Check diff %+v", factFilter, row)
				}
				if factFilter != "" && row.Fact != factFilter {
					t.Errorf("fact=%q: leaked non-matching fact diff %+v", factFilter, row)
				}
			}
		}
	})

	t.Run("entity Check does not rewrite literal choice args", func(t *testing.T) {
		diff, err := InspectFactsDiff(opts, "test_filtered.py::test_choice_left", "test_filtered.py::test_choice_right", "Check", "check_kind")
		if err != nil {
			t.Fatalf("InspectFactsDiff: %v", err)
		}
		for _, row := range diff.Diffs {
			if strings.HasPrefix(row.Arg, "left:") || strings.HasPrefix(row.Arg, "right:") {
				t.Errorf("literal choice arg must not be side-qualified: %+v", row)
			}
		}
	})

	t.Run("narrow filtered diff avoids unrelated high-cardinality truncation while preserving selected truncation", func(t *testing.T) {
		var manyValues strings.Builder
		manyValues.WriteString("from prod import compute\n\ndef test_many_left():\n")
		for i := 0; i < 270; i++ {
			fmt.Fprintf(&manyValues, "    v%d = %d\n", i, i)
		}
		manyValues.WriteString("    x = compute(1)\n    assert x == 2\n\ndef test_many_right():\n")
		for i := 0; i < 270; i++ {
			fmt.Fprintf(&manyValues, "    v%d = %d\n", i, i)
		}
		manyValues.WriteString("    x = compute(1)\n    assert x\n")
		if err := os.WriteFile(filepath.Join(dir, "test_many.py"), []byte(manyValues.String()), 0600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", "test_many.py")

		fullRep, err := InspectFacts(opts, "test_many.py::test_many_left", "", "")
		if err != nil {
			t.Fatalf("InspectFacts(full): %v", err)
		}
		if !fullRep.Truncated {
			t.Fatalf("expected full report with 270+ values to truncate")
		}

		narrowDiff, err := InspectFactsDiff(opts, "test_many.py::test_many_left", "test_many.py::test_many_right", "Check", "check_kind")
		if err != nil {
			t.Fatalf("InspectFactsDiff(narrow): %v", err)
		}
		if len(narrowDiff.Warnings) != 0 {
			t.Errorf("narrow Check diff must not inherit unrelated Value truncation warnings, got %v", narrowDiff.Warnings)
		}
		if len(narrowDiff.Diffs) == 0 {
			t.Errorf("expected Check check_kind diffs on narrow comparison, got none")
		}

		selectedTruncDiff, err := InspectFactsDiff(opts, "test_many.py::test_many_left", "test_many.py::test_many_right", "Value", "flows_to")
		if err != nil {
			t.Fatalf("InspectFactsDiff(selected truncating): %v", err)
		}
		if len(selectedTruncDiff.Warnings) == 0 {
			t.Errorf("expected truncation warning when selected Value/flows_to fact truncates")
		}
	})

	t.Run("ambiguous operand slots warn for full and Value diffs but not unrelated narrow kind", func(t *testing.T) {
		left := &FactReport{
			Path: "ambig.py", Test: "test_l",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_l"},
				{Kind: "Operation", Index: 0, Label: "compute(1)", Signature: "compute"},
				{Kind: "Value", Index: 0, Label: "10", Role: "literal", Signature: "kind=literal;raw=10"},
				{Kind: "Value", Index: 1, Label: "20", Role: "literal", Signature: "kind=literal;raw=20"},
				{Kind: "Check", Index: 0, Label: "assert x == v", Signature: "eq", Operands: []string{"Value#0"}},
				{Kind: "Check", Index: 1, Label: "assert x == v", Signature: "eq", Operands: []string{"Value#0"}},
			},
		}
		right := &FactReport{
			Path: "ambig.py", Test: "test_r",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_r"},
				{Kind: "Operation", Index: 0, Label: "compute(1)", Signature: "compute"},
				{Kind: "Value", Index: 0, Label: "30", Role: "literal", Signature: "kind=literal;raw=30"},
				{Kind: "Value", Index: 1, Label: "40", Role: "literal", Signature: "kind=literal;raw=40"},
				{Kind: "Check", Index: 0, Label: "assert x == v", Signature: "eq", Operands: []string{"Value#0"}},
				{Kind: "Check", Index: 1, Label: "assert x == v", Signature: "eq", Operands: []string{"Value#1"}},
			},
		}
		if len(diffFacts(left, right, "", "").Warnings) == 0 {
			t.Errorf("expected ambiguous operand-slot warning in full diff")
		}
		if len(diffFacts(left, right, "Value", "").Warnings) == 0 {
			t.Errorf("expected ambiguous operand-slot warning in Value diff")
		}
		if got := diffFacts(left, right, "Operation", "").Warnings; len(got) != 0 {
			t.Errorf("unrelated Operation diff must not emit Value operand-slot warning, got %v", got)
		}
		// Overall structural comparability warning is retained even under narrow entity filter.
		unrelR := &FactReport{
			Path: "unrel.py", Test: "test_u",
			Entities: []EntityFacts{
				{Kind: "Test", Index: 0, Label: "test_u"},
				{Kind: "Operation", Index: 0, Label: "other()", Signature: "other"},
			},
		}
		if len(diffFacts(left, unrelR, "Operation", "").Warnings) == 0 {
			t.Errorf("expected overall structural comparability warning under narrow Operation filter")
		}
	})
}
