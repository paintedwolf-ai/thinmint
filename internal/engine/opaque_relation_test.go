package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func loadRevisionPlan(t *testing.T) *query.Plan {
	t.Helper()
	var sources []query.Source
	predEntries, err := os.ReadDir(filepath.Join("..", "..", "predicates"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range predEntries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}
		path := filepath.Join("..", "..", "predicates", entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, query.Source{Name: filepath.Join("predicates", entry.Name()), Data: data})
	}
	for _, ruleFile := range []string{"changes.yaml", "lost.yaml"} {
		path := filepath.Join("..", "..", "rules", ruleFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, query.Source{Name: filepath.Join("rules", ruleFile), Data: data})
	}
	plan, err := query.Compile(sources, Registry())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func traceOpaquePair(t *testing.T, path, template, beforeBody, afterBody string) (*arena, *change, *graph.Test, *graph.Test) {
	t.Helper()
	_, before := traceTest(t, path, fmt.Sprintf(template, beforeBody))
	_, after := traceTest(t, path, fmt.Sprintf(template, afterBody))
	a := newArena()
	c, known := a.delta(before, after)
	if !known || c == nil {
		t.Fatalf("%s: delta(%q -> %q) returned known=%v, c=%+v", path, beforeBody, afterBody, known, c)
	}
	return a, c, before, after
}

func ruleTruth(t *testing.T, plan *query.Plan, ruleID string, a *arena, c *change) query.Truth {
	t.Helper()
	trace, err := plan.TraceRule(ruleID, "change", a.revision(c), a.fact)
	if err != nil {
		t.Fatalf("%s: %v", ruleID, err)
	}
	if len(trace.Bindings) == 0 {
		return query.False
	}
	return trace.Bindings[0].Truth
}

func TestOpaqueRelationOrderingAcrossSurfaces(t *testing.T) {
	// Rust's std check table (internal/frameworks/tables/checks/rust-std.yaml)
	// has no ordered comparison rows (assert!, assert_eq!, assert_ne!, matches! only),
	// so opaque ordered rows are verified across Go, Python, JS, TS, and TSX.
	const (
		goTpl = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
func TestCase(t *testing.T) { x := read(); %s }`
		pyTpl = `from unittest import TestCase
class TestSample(TestCase):
    def test_case(self):
        x = read()
        %s
`
		webTpl = `import { test, expect } from 'vitest';
test('case', () => { const x = read(); %s });`
	)
	type pairCase struct {
		name, before, after string
		same                bool
	}
	surfaces := []struct {
		name, path, tpl string
		cases           []pairCase
	}{
		{
			name: "go",
			path: "sample_test.go",
			tpl:  goTpl,
			cases: []pairCase{
				{"weakened", "assert.Greater(t, x, 0)", "assert.GreaterOrEqual(t, x, 0)", false},
				{"strengthened", "assert.GreaterOrEqual(t, x, 0)", "assert.Greater(t, x, 0)", false},
				{"unchanged", "assert.Greater(t, x, 0)", "assert.Greater(t, x, 0)", true},
				{"negated_order", "assert.Greater(t, x, 0)", "assert.LessOrEqual(t, x, 0)", false},
				{"changed_operand", "assert.Greater(t, x, 0)", "assert.Greater(t, x, 1)", false},
				{"reworded_message", `assert.Greater(t, x, 0, "old")`, `assert.Greater(t, x, 0, "new")`, true},
			},
		},
		{
			name: "py",
			path: "test_sample.py",
			tpl:  pyTpl,
			cases: []pairCase{
				{"weakened", "self.assertGreater(x, 0)", "self.assertGreaterEqual(x, 0)", false},
				{"strengthened", "self.assertGreaterEqual(x, 0)", "self.assertGreater(x, 0)", false},
				{"unchanged", "self.assertGreater(x, 0)", "self.assertGreater(x, 0)", true},
				{"negated_order", "self.assertGreater(x, 0)", "self.assertLessEqual(x, 0)", false},
				{"changed_operand", "self.assertGreater(x, 0)", "self.assertGreater(x, 1)", false},
				{"reworded_message", `self.assertGreater(x, 0, "old")`, `self.assertGreater(x, 0, "new")`, true},
			},
		},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		surfaces = append(surfaces, struct {
			name, path, tpl string
			cases           []pairCase
		}{
			name: ext,
			path: "sample.test." + ext,
			tpl:  webTpl,
			cases: []pairCase{
				{"weakened", "expect(x).toBeGreaterThan(0)", "expect(x).toBeGreaterThanOrEqual(0)", false},
				{"strengthened", "expect(x).toBeGreaterThanOrEqual(0)", "expect(x).toBeGreaterThan(0)", false},
				{"unchanged", "expect(x).toBeGreaterThan(0)", "expect(x).toBeGreaterThan(0)", true},
				{"negated", "expect(x).toBeGreaterThan(0)", "expect(x).not.toBeGreaterThan(0)", false},
				{"changed_operand", "expect(x).toBeGreaterThan(0)", "expect(x).toBeGreaterThan(1)", false},
				{"reworded_message", `expect(x, "old").toBeGreaterThan(0)`, `expect(x, "new").toBeGreaterThan(0)`, true},
			},
		})
	}
	plan := loadRevisionPlan(t)
	for _, s := range surfaces {
		for _, tc := range s.cases {
			t.Run(s.name+"/"+tc.name, func(t *testing.T) {
				a, c, before, after := traceOpaquePair(t, s.path, s.tpl, tc.before, tc.after)
				if len(before.Checks) != 1 || len(after.Checks) != 1 {
					t.Fatalf("expected 1 check on each side, got %d and %d", len(before.Checks), len(after.Checks))
				}
				bc, ac := before.Checks[0], after.Checks[0]
				if !bc.Relation.Present || !ac.Relation.Present {
					t.Fatalf("expected Relation.Present=true on both checks: before=%+v after=%+v", bc.Relation, ac.Relation)
				}
				if tc.same {
					if len(c.removed) != 0 || len(c.added) != 0 {
						t.Fatalf("expected cancellation, got removed=%d added=%d (before=%+v after=%+v)", len(c.removed), len(c.added), bc.Relation, ac.Relation)
					}
					return
				}
				if revisionCheckKey(bc) == revisionCheckKey(ac) {
					t.Fatalf("distinct opaque checks collided: before=%+v after=%+v", bc.Relation, ac.Relation)
				}
				if len(c.removed) != 1 || len(c.added) != 1 || !c.uncertainValues || len(c.alternatives) != 0 {
					t.Fatalf("expected non-canceling uncertain delta, got removed=%d added=%d uncertainValues=%v alts=%d",
						len(c.removed), len(c.added), c.uncertainValues, len(c.alternatives))
				}
				for _, ruleID := range []string{"T502", "T504", "T651", "T654"} {
					if got := ruleTruth(t, plan, ruleID, a, c); got == query.True {
						t.Errorf("%s falsely matched changed opaque relation (%s -> %s)", ruleID, tc.before, tc.after)
					}
				}
			})
		}
	}
}

func TestOpaqueRelationFullMeaning(t *testing.T) {
	t.Run("go_equal_values_opposite", func(t *testing.T) {
		const tpl = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
func TestCase(t *testing.T) { want, got := read(), read(); %s }`
		_, c, before, after := traceOpaquePair(t, "sample_test.go", tpl,
			"assert.EqualValues(t, want, got)",
			"assert.NotEqualValues(t, want, got)",
		)
		bc, ac := before.Checks[0], after.Checks[0]
		if bc.Kind != "condition" || ac.Kind != "condition" {
			t.Fatalf("expected opaque condition checks, got %q and %q", bc.Kind, ac.Kind)
		}
		if bc.Relation.Kind == ac.Relation.Kind || !slices.Equal(bc.Relation.Compares, ac.Relation.Compares) {
			t.Fatalf("expected distinct Kind with shared Compares: before=%+v after=%+v", bc.Relation, ac.Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("EqualValues and NotEqualValues canceled: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	for _, ext := range []string{"js", "ts", "tsx"} {
		const tpl = `import { test, expect } from 'vitest';
test('case', () => { const a = read(), b = other(); %s });`
		path := "sample.test." + ext

		t.Run(ext+"/strict_equal_vs_equal", func(t *testing.T) {
			_, c, before, after := traceOpaquePair(t, path, tpl,
				"expect(a).toStrictEqual(b)",
				"expect(a).toEqual(b)",
			)
			bc, ac := before.Checks[0], after.Checks[0]
			if !bc.Relation.Present || !ac.Relation.Present || slices.Equal(bc.Relation.Compares, ac.Relation.Compares) {
				t.Fatalf("expected distinct Compares: before=%+v after=%+v", bc.Relation, ac.Relation)
			}
			if len(c.removed) != 1 || len(c.added) != 1 || !c.uncertainValues {
				t.Fatalf("toStrictEqual and toEqual canceled: removed=%d added=%d uncertainValues=%v", len(c.removed), len(c.added), c.uncertainValues)
			}
		})

		t.Run(ext+"/equal_vs_match_object", func(t *testing.T) {
			_, c, before, after := traceOpaquePair(t, path, tpl,
				"expect(a).toEqual(b)",
				"expect(a).toMatchObject(b)",
			)
			bc, ac := before.Checks[0], after.Checks[0]
			if !bc.Relation.Present || !ac.Relation.Present || revisionCheckKey(bc) == revisionCheckKey(ac) {
				t.Fatalf("toEqual and toMatchObject collided: before=%+v after=%+v", bc.Relation, ac.Relation)
			}
			if len(c.removed) != 1 || len(c.added) != 1 || !c.uncertainValues {
				t.Fatalf("toEqual and toMatchObject canceled: removed=%d added=%d uncertainValues=%v", len(c.removed), len(c.added), c.uncertainValues)
			}
		})

		t.Run(ext+"/changed_view", func(t *testing.T) {
			_, c, before, after := traceOpaquePair(t, path, tpl,
				"expect(a).toHaveLength(1)",
				"expect(a).toEqual(1)",
			)
			bc, ac := before.Checks[0], after.Checks[0]
			if bc.Relation.View != "size" || ac.Relation.View != "" {
				t.Fatalf("expected view size vs empty: before=%+v after=%+v", bc.Relation, ac.Relation)
			}
			if len(c.removed) != 1 || len(c.added) != 1 {
				t.Fatalf("view change canceled: removed=%d added=%d", len(c.removed), len(c.added))
			}
		})
	}

	t.Run("absent_relation_distinct_from_present_empty_kind", func(t *testing.T) {
		absent := &graph.Check{Kind: "condition"}
		present := &graph.Check{Kind: "condition", Relation: graph.CheckRelation{Present: true}}
		if revisionCheckKey(absent) == revisionCheckKey(present) {
			t.Fatal("absent relation collided with present empty-kind relation")
		}
	})
}

func TestOpaqueRelationNeighborsAndSwap(t *testing.T) {
	const tpl = `import { test, expect } from 'vitest';
test('case', () => { const a = read(), b = other(); %s });`

	t.Run("changed_next_to_unchanged", func(t *testing.T) {
		_, c, _, _ := traceOpaquePair(t, "sample.test.ts", tpl,
			"expect(a).toBeGreaterThan(0); expect(b).toBeGreaterThan(1);",
			"expect(a).toBeGreaterThanOrEqual(0); expect(b).toBeGreaterThan(1);",
		)
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("expected only changed pair in delta, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if c.removed[0].Relation.Kind != "gt" || c.added[0].Relation.Kind != "ge" {
			t.Fatalf("unexpected delta relations: removed=%+v added=%+v", c.removed[0].Relation, c.added[0].Relation)
		}
	})

	t.Run("swapped_opaque_checks_cancel", func(t *testing.T) {
		_, c, _, _ := traceOpaquePair(t, "sample.test.ts", tpl,
			"expect(a).toBeGreaterThan(0); expect(b).toBeGreaterThanOrEqual(1);",
			"expect(b).toBeGreaterThanOrEqual(1); expect(a).toBeGreaterThan(0);",
		)
		if len(c.removed) != 0 || len(c.added) != 0 {
			t.Fatalf("swapped opaque checks did not cancel: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})
}

func TestOpaqueRelationT504Interactions(t *testing.T) {
	plan := loadRevisionPlan(t)
	const tpl = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
func TestCase(t *testing.T) { x := read(); y := other(); %s }`

	// Mixed case: before has opaque Greater + exact Equal; after has only opaque GreaterOrEqual.
	// Because Greater and GreaterOrEqual no longer cancel, added is non-empty and T504
	// must not guess that the opaque GreaterOrEqual leaves y unconstrained.
	t.Run("changed_opaque_with_removed_exact", func(t *testing.T) {
		a, c, _, _ := traceOpaquePair(t, "sample_test.go", tpl,
			"assert.Greater(t, x, 0); assert.Equal(t, 2, y);",
			"assert.GreaterOrEqual(t, x, 0);",
		)
		if len(c.removed) != 2 || len(c.added) != 1 {
			t.Fatalf("expected removed=2 added=1, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got == query.True {
			t.Fatalf("T504 matched despite non-empty opaque added check")
		}
	})

	// Control: unchanged opaque EqualValues beside a removed exact check.
	// EqualValues must cancel cleanly so T504 still reports the dropped exact check.
	t.Run("unchanged_opaque_with_removed_exact", func(t *testing.T) {
		a, c, _, _ := traceOpaquePair(t, "sample_test.go", tpl,
			"assert.EqualValues(t, 1, x); assert.Equal(t, 2, y);",
			"assert.EqualValues(t, 1, x);",
		)
		if len(c.removed) != 1 || len(c.added) != 0 {
			t.Fatalf("expected removed=1 added=0, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got != query.True {
			t.Fatalf("T504 = %v, want true for removed exact check beside unchanged EqualValues", got)
		}
	})

	// Evaluated twin: strict bound loosened on a known JS number alongside a
	// removed exact check. Because added is non-empty, T504 stays non-true
	// even when both bound checks are understood.
	t.Run("evaluated_bound_loosened_with_removed_exact", func(t *testing.T) {
		const jsTpl = `import { test, expect } from 'vitest';
function read(n) { return n + 1; }
test('case', () => { const x = read(1); const y = other(); %s });`
		a, c, before, after := traceOpaquePair(t, "sample.test.js", jsTpl,
			"expect(x).toBeGreaterThan(0); expect(y).toBe(2);",
			"expect(x).toBeGreaterThanOrEqual(0);",
		)
		if before.Checks[0].Kind != "condition" || before.Checks[0].Variant != "gt" || after.Checks[0].Variant != "ge" {
			t.Fatalf("expected evaluated bound variants gt/ge, got %+v and %+v", before.Checks[0], after.Checks[0])
		}
		if len(c.removed) != 2 || len(c.added) != 1 {
			t.Fatalf("expected removed=2 added=1, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got == query.True {
			t.Fatalf("T504 matched evaluated loosened bound with non-empty added")
		}
	})
}

func TestEvaluatedEquivalentFormsStillCancel(t *testing.T) {
	plan := loadRevisionPlan(t)

	t.Run("go_if_not_equal_to_assert_equal", func(t *testing.T) {
		const tpl = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
func TestCase(t *testing.T) { got := read(); %s }`
		_, c, before, after := traceOpaquePair(t, "sample_test.go", tpl,
			"if got != 2 { t.Fatal() }",
			"assert.Equal(t, 2, got)",
		)
		if before.Checks[0].Kind != "equal" || after.Checks[0].Kind != "equal" {
			t.Fatalf("expected evaluated equal checks, got %q and %q", before.Checks[0].Kind, after.Checks[0].Kind)
		}
		if before.Checks[0].Relation.Present || !after.Checks[0].Relation.Present {
			t.Fatalf("expected absent vs present Relation, got %+v and %+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 0 || len(c.added) != 0 {
			t.Fatalf("evaluated Go equivalents failed to cancel: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("go_if_not_equal_to_assert_equal_with_removed_exact", func(t *testing.T) {
		const tpl = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
func TestCase(t *testing.T) { got := read(); y := other(); %s }`
		a, c, _, _ := traceOpaquePair(t, "sample_test.go", tpl,
			"if got != 2 { t.Fatal() }; assert.Equal(t, 3, y)",
			"assert.Equal(t, 2, got)",
		)
		if len(c.removed) != 1 || len(c.added) != 0 {
			t.Fatalf("expected removed=1 added=0, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got != query.True {
			t.Fatalf("T504 = %v, want true for removed exact check beside rewritten equal", got)
		}
	})

	t.Run("py_assert_eq_to_unittest_assert_equal", func(t *testing.T) {
		const tpl = `from unittest import TestCase
class TestSample(TestCase):
    def test_case(self):
        got = read()
        %s
`
		_, c, before, after := traceOpaquePair(t, "test_sample.py", tpl,
			"assert got == 2",
			"self.assertEqual(got, 2)",
		)
		if before.Checks[0].Kind != "equal" || after.Checks[0].Kind != "equal" {
			t.Fatalf("expected evaluated equal checks, got %q and %q", before.Checks[0].Kind, after.Checks[0].Kind)
		}
		if before.Checks[0].Relation.Present || !after.Checks[0].Relation.Present {
			t.Fatalf("expected absent vs present Relation, got %+v and %+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 0 || len(c.added) != 0 {
			t.Fatalf("evaluated Python equivalents failed to cancel: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("js_chai_strict_equal_to_deep_equal", func(t *testing.T) {
		const tpl = `import {assert} from 'chai';
test('case', () => { const got = read(); %s });`
		_, c, before, after := traceOpaquePair(t, "sample.test.js", tpl,
			"assert.strictEqual(got, 2);",
			"assert.deepEqual(got, 2);",
		)
		if before.Checks[0].Kind != "equal" || after.Checks[0].Kind != "equal" {
			t.Fatalf("expected evaluated equal checks, got %q and %q", before.Checks[0].Kind, after.Checks[0].Kind)
		}
		if slices.Equal(before.Checks[0].Relation.Compares, after.Checks[0].Relation.Compares) {
			t.Fatalf("expected distinct Compares, got %+v and %+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 0 || len(c.added) != 0 {
			t.Fatalf("evaluated Chai equivalents failed to cancel: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})
}

func TestOpaqueRelationNotUsedForReplayOrConstantProof(t *testing.T) {
	_, test := traceTest(t, "sample.test.ts", "import { test, expect } from 'vitest'; test('case', () => { const x = read(); expect(x).toBeGreaterThan(limit()); });")
	if len(test.Checks) != 1 {
		t.Fatalf("expected 1 check, got %d", len(test.Checks))
	}
	c := test.Checks[0]
	if c.Kind != "condition" || c.Variant != "" || !c.Relation.Present || c.Relation.Kind != "gt" {
		t.Fatalf("unexpected check: kind=%q variant=%q relation=%+v", c.Kind, c.Variant, c.Relation)
	}
	if _, _, ok := revisionConstraint(c); ok {
		t.Fatal("revisionConstraint used opaque check relation")
	}
	if cause, _ := positiveConstantCause(c); cause != "" {
		t.Fatalf("positiveConstantCause returned %q for opaque check", cause)
	}
	if got := lostOracle(c, c, revisionWrites{}); got != query.Unknown {
		t.Fatalf("lostOracle = %v, want unknown for opaque check", got)
	}
	a := newArena()
	ch := &change{before: test, after: test, removed: test.Checks, added: test.Checks}
	if losses, _ := a.lostObservations(ch); len(losses) != 0 {
		t.Fatalf("lostObservations emitted %d losses for opaque check", len(losses))
	}
}

func TestOpaqueRelationOpenCheck(t *testing.T) {
	plan := loadRevisionPlan(t)
	const tpl = `import { test, expect } from 'vitest';
test('case', () => { const a = read(), b = other(), y = other(); %s });`

	t.Run("changed_unread_option", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "sample.test.ts", tpl,
			"expect(a).toBe(b, {flag: true});",
			"expect(a).toBe(b, {flag: false});",
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected Open=true on both checks: before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("open checks with changed unread option canceled: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("reworded_message_on_open_check", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "sample.test.ts", tpl,
			`expect(a, "old").toBe(b, {flag: true});`,
			`expect(a, "new").toBe(b, {flag: true});`,
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected Open=true on both checks: before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("open checks with reworded message canceled: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("unchanged_open_check_with_removed_exact", func(t *testing.T) {
		a, c, before, after := traceOpaquePair(t, "sample.test.ts", tpl,
			"expect(a).toBe(b, {flag: true}); expect(y).toBe(2);",
			"expect(a).toBe(b, {flag: true});",
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected Open=true on both open checks: before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 0 {
			t.Fatalf("expected removed=1 added=0, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got != query.True {
			t.Fatalf("T504 = %v, want true for removed exact check beside unchanged open check", got)
		}
	})
}

func TestOpaqueRelationOpenThrows(t *testing.T) {
	plan := loadRevisionPlan(t)
	const (
		pyTpl = `import pytest
def test_case():
    y = other()
    %s
`
		jsTpl = `import { test, expect } from 'vitest';
test('case', () => { const y = other(); %s });`
	)

	t.Run("py_changed_unread_arg", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "test_sample.py", pyTpl,
			"with pytest.raises(ValueError, unknown=1):\n        boom()",
			"with pytest.raises(ValueError, unknown=2):\n        boom()",
		)
		bc, ac := before.Checks[0], after.Checks[0]
		if bc.Kind != "throws" || !bc.Relation.Open || !ac.Relation.Open {
			t.Fatalf("expected open throws checks, got before=(%s,%+v) after=(%s,%+v)", bc.Kind, bc.Relation, ac.Kind, ac.Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("open throws with changed unread arg canceled: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("js_changed_unread_arg", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "sample.test.js", jsTpl,
			"expect(() => boom()).toThrow(Error, {flag: true});",
			"expect(() => boom()).toThrow(Error, {flag: false});",
		)
		bc, ac := before.Checks[0], after.Checks[0]
		if bc.Kind != "throws" || !bc.Relation.Open || !ac.Relation.Open {
			t.Fatalf("expected open throws checks, got before=(%s,%+v) after=(%s,%+v)", bc.Kind, bc.Relation, ac.Kind, ac.Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("JS open throws with changed unread arg canceled: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("py_unchanged_open_throws_with_removed_exact", func(t *testing.T) {
		a, c, before, after := traceOpaquePair(t, "test_sample.py", pyTpl,
			"with pytest.raises(ValueError, unknown=1):\n        boom()\n    assert y == 2",
			"with pytest.raises(ValueError, unknown=1):\n        boom()",
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected open throws checks, got before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		if len(c.removed) != 1 || len(c.added) != 0 {
			t.Fatalf("expected removed=1 added=0, got removed=%d added=%d", len(c.removed), len(c.added))
		}
		if got := ruleTruth(t, plan, "T504", a, c); got != query.True {
			t.Fatalf("T504 = %v, want true for removed exact check beside unchanged open throws", got)
		}
	})

	t.Run("py_body_edit_open_throws_unchanged", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "test_sample.py", pyTpl,
			"with pytest.raises(ValueError, unknown=1):\n        boom(1)",
			"with pytest.raises(ValueError, unknown=1):\n        boom(2)",
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected open throws checks, got before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		// Python's with-statement body is outside pytest.raises(...), so ExpressionHash agrees.
		if len(c.removed) != 0 || len(c.added) != 0 {
			t.Fatalf("Python open throws with only body edit failed to cancel: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})

	t.Run("js_body_edit_open_throws_unchanged", func(t *testing.T) {
		_, c, before, after := traceOpaquePair(t, "sample.test.js", jsTpl,
			"expect(() => boom(1)).toThrow(Error, {flag: true});",
			"expect(() => boom(2)).toThrow(Error, {flag: true});",
		)
		if !before.Checks[0].Relation.Open || !after.Checks[0].Relation.Open {
			t.Fatalf("expected open throws checks, got before=%+v after=%+v", before.Checks[0].Relation, after.Checks[0].Relation)
		}
		// JS ExpressionHash includes the wrapped arrow-function body inside expect(...).toThrow(...).
		if len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("expected JS wrapped body edit to change ExpressionHash: removed=%d added=%d", len(c.removed), len(c.added))
		}
	})
}
