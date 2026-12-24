package query

import (
	"slices"
	"testing"
)

const (
	leftFact  = "{fact: [same, block, block]}"
	rightFact = "{fact: [contains, program.blocks, block]}"
)

func evaluatePair(plan *Plan, left, right Truth) Truth {
	return outcome(plan.Eval("unit", graph(false), func(name string, _ []any) Truth {
		switch name {
		case "same":
			return left
		case "contains":
			return right
		default:
			panic("unexpected fact " + name)
		}
	}))
}

func TestThreeValuedTruthTables(t *testing.T) {
	t.Parallel()
	truths := []Truth{False, Unknown, True}
	for _, tc := range []struct {
		expr string
		want [3][3]Truth
	}{
		{"{not: " + leftFact + "}", [3][3]Truth{{True, True, True}, {Unknown, Unknown, Unknown}, {False, False, False}}},
		{"{all: [" + leftFact + ", " + rightFact + "]}", [3][3]Truth{{False, False, False}, {False, Unknown, Unknown}, {False, Unknown, True}}},
		{"{any: [" + leftFact + ", " + rightFact + "]}", [3][3]Truth{{False, Unknown, True}, {Unknown, Unknown, True}, {True, True, True}}},
	} {
		plan := build(t, rule(tc.expr))
		for i, left := range truths {
			for j, right := range truths {
				if got := evaluatePair(plan, left, right); got != tc.want[i][j] {
					t.Errorf("%s (%s,%s) = %s, want %s", tc.expr, left, right, got, tc.want[i][j])
				}
			}
		}
	}
}

func TestRefinementIsMonotone(t *testing.T) {
	t.Parallel()
	for _, expr := range []string{
		"{all: [" + leftFact + ", " + rightFact + "]}",
		"{any: [" + leftFact + ", " + rightFact + "]}",
		"{all: [" + leftFact + ", {not: " + rightFact + "}]}",
		"{any: [{not: " + leftFact + "}, " + rightFact + "]}",
	} {
		plan := build(t, rule(expr))
		for _, left := range []Truth{True, False} {
			for _, right := range []Truth{True, False} {
				full := evaluatePair(plan, left, right)
				for _, partial := range [][2]Truth{{Unknown, right}, {left, Unknown}, {Unknown, Unknown}} {
					if got := evaluatePair(plan, partial[0], partial[1]); got != Unknown && got != full {
						t.Errorf("%s (%s,%s) = %s, refined to (%s,%s) = %s", expr, partial[0], partial[1], got, left, right, full)
					}
				}
			}
		}
	}
}

// An unknown answer names every input that it waits for, and none that it would
// be the same without. The answer of a predicate that was asked before is taken
// from memory, with its name.
func TestUnknownNamesWhatItWaitsFor(t *testing.T) {
	t.Parallel()
	const asked = "schema: thinmint.rules/v1\npredicates:\n- name: p.left\n  params: [{block: Block}]\n  where: " + leftFact + "\n"
	left := "{call: [p.left, block]}"
	for name, tc := range map[string]struct {
		expr        string
		left, right Truth
		want        []string
	}{
		"both":                     {"{all: [" + leftFact + ", " + rightFact + "]}", Unknown, Unknown, []string{"same", "contains"}},
		"one, and one that holds":  {"{all: [" + leftFact + ", " + rightFact + "]}", Unknown, True, []string{"same"}},
		"decided by the other":     {"{all: [" + leftFact + ", " + rightFact + "]}", Unknown, False, nil},
		"decided inside":           {"{any: [{all: [" + leftFact + ", {not: " + rightFact + "}]}, {not: " + rightFact + "}]}", Unknown, True, nil},
		"the other branch is open": {"{any: [{all: [" + rightFact + ", " + leftFact + "]}, " + leftFact + "]}", Unknown, False, []string{"same"}},
		"from memory":              {"{all: [{any: [{not: {any: [" + left + ", {not: " + rightFact + "}]}}, " + rightFact + "]}, " + left + "]}", Unknown, True, []string{"same"}},
	} {
		t.Run(name, func(t *testing.T) {
			res := build(t, rule(tc.expr), Source{Name: "asked.yaml", Data: []byte(asked)}).Eval("unit", graph(false), func(name string, _ []any) Truth {
				if name == "same" {
					return tc.left
				}
				return tc.right
			})
			var got []string
			for _, gap := range res.Open {
				got = append(got, gap.Name)
			}
			if !slices.Equal(got, tc.want) || (res.Unknown > 0) != (len(tc.want) > 0) {
				t.Errorf("%d unknown, waiting for %q, want %q", res.Unknown, got, tc.want)
			}
		})
	}
}
