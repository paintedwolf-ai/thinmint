package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestErasedWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, tc := range []struct {
			expression, read string
			before           bool
		}{
			{"++items[0]", "items[0]", false},
			{"++items[0]!", "items[0]", false},
			{"items[0]!++", "items[0]", true},
			{"box.n += 3", "box.n", false},
			{"(box as any).n = 3", "box.n", false},
			{"(box satisfies {n:number})['n'] += 3", "box.n", false},
			{"(items as number[])[0] = 3", "items[0]", false},
			{"items[0] = 3", "(items as number[])[0]", false},
			{"alias[0] = 3", "items[0]", false},
			{"(box.n as number) += 3", "box.n", false},
			{"(n satisfies number) = 3", "n", false},
			{"(n!)!++", "n", true},
		} {
			t.Run(surface+"/"+tc.expression, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('update', () => {
  const items = [1], box = {n: 1}
  const alias = items as number[]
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
				updated := now[0] == now[1] || now[1].Kind == "member" && slices.Contains(now[1].Deps, now[0])
				if updated == tc.before || (old[0] == old[1]) != tc.before {
					t.Errorf("result matches updated value %t, original %t", updated, old[0] == old[1])
				}
			})
		}
	}
}

func TestRuntimeConversionKeepsDistinctResult(t *testing.T) {
	g := branchTest(t, "rs", "src/lib.rs", `#[test] fn convert() {
    let n = 257u16;
    let narrowed = n as u8;
    assert_eq!(narrowed as u16, n);
}`)
	if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
		t.Fatalf("checks %v", g.Checks)
	}
	left, right := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
	if left == right || !graph.ValueDependsOn(left, right) {
		t.Error("runtime conversion must produce a new value derived from the original")
	}
}

func TestDestructuredWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, write := range []string{"[n!] = [saved]", "{key: n!} = {key: saved}"} {
			t.Run(surface+"/"+write, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('recover', () => {
  const saved = 7
  let n = 0;
  (`+write+`)
  expect(n).toBe(saved)
})`)
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 || g.Checks[0].Operands[0] != g.Checks[0].Operands[1] {
					t.Errorf("did not store the unpacked value")
				}
			})
		}
	}
}
