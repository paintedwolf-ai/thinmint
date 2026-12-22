package query

import "testing"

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
