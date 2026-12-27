package lower

import "testing"

func TestCompileChecks(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, tc := range []struct {
			name, body              string
			build, runtime, reached int
		}{
			{"direct", "assertType<number>(4)", 1, 0, 0},
			{"chain", "expectTypeOf<number>().not.toBeString()", 1, 0, 0},
			{"held", "const guard = expectTypeOf(4); guard.toBeNumber()", 1, 0, 0},
			{"after exit", "return; expectTypeOf(4).toEqualTypeOf<number>()", 1, 0, 0},
			{"unused function", "const dormant = () => { expectTypeOf(4).toBeNumber(); expect(true).toBeTruthy() }", 1, 1, 0},
			{"mixed", "expectTypeOf(4).toBeNumber(); expect(true).toBeTruthy()", 1, 1, 1},
			{"argument", "expectTypeOf(expect(true).toBeTruthy()).toBeVoid()", 1, 1, 1},
		} {
			t.Run(surface+"/"+tc.name, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect, assertType, expectTypeOf} from 'vitest'
it('unit',()=>{ `+tc.body+` })`)
				if len(g.Checks) != tc.runtime || g.CheckCount() != tc.build+tc.runtime {
					t.Errorf("runtime %d, total %d", len(g.Checks), g.CheckCount())
				}
				if len(g.Paths) != 1 || len(g.Paths[0].Checks) != tc.reached {
					t.Errorf("paths %+v, want one with %d runtime checks", g.Paths, tc.reached)
				}
			})
		}
	}
}
