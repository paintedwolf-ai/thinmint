package lower

import "testing"

func TestErasedWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, tc := range []struct {
			expression, read string
			before           bool
		}{
			{"++items[0]", "items[0]", false},
			{"++items[0]!", "items[0]", false},
			{"items[0]!++", "items[0]", true},
			{"(box.n as number) += 3", "box.n", false},
			{"(n satisfies number) = 3", "n", false},
			{"(n!)!++", "n", true},
		} {
			t.Run(surface+"/"+tc.expression, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('update', () => {
  const items = [1], box = {n: 1}
  let n = 1
  const old = `+tc.read+`
  const result = (`+tc.expression+`)
  expect(result).toBe(`+tc.read+`)
  expect(result).toBe(old)
})`)
				if len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
					t.Fatalf("expected two comparisons, got %+v", g.Checks)
				}
				now, old := g.Checks[0].Operands, g.Checks[1].Operands
				if (now[0] == now[1]) == tc.before || (old[0] == old[1]) != tc.before {
					t.Errorf("result matches updated value %t, original %t", now[0] == now[1], old[0] == old[1])
				}
			})
		}
	}
}
