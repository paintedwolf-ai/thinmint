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

func TestVoidEvaluatesItsOperandOnce(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, body := range []string{
			"void verify();",
			"const value = void verify(); if (value) expect(0).toBe(1);",
			"if (void verify()) expect(0).toBe(1);",
			"function run() { return void verify() } if (run()) expect(0).toBe(1);",
		} {
			g := branchTest(t, ext, "unit.test."+ext, `import {it, expect} from "vitest"
it("unit", () => {
    function verify() { expect(1).toBe(1); return true }
    `+body+`
})`)
			if len(g.Paths) != 1 || len(g.Paths[0].Checks) != 1 || g.Paths[0].Checks[0].Span.Line != 3 || !g.ChecksClosed() {
				t.Errorf("%s %s: %d checks, %d paths, closed %t", ext, body, len(g.Checks), len(g.Paths), g.ChecksClosed())
			}
		}
	}
}

func TestNullishOperandEffects(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		binding := "value"
		if ext != "js" {
			binding = "value: any"
		}
		for _, tc := range []struct {
			expr string
			null bool
		}{
			{"void 1", true}, {"undefined", true}, {"null", true},
			{"false", false}, {"0", false}, {"''", false},
		} {
			g := branchTest(t, ext, "value.test."+ext, `test('value', () => {
    const `+binding+` = `+tc.expr+`
    value ?? expect(true).toBe(true)
    value?.toString(expect(false).toBe(false))
})`)
			want := 4
			if tc.null {
				want = 3
			}
			if len(g.Paths) != 1 || len(g.Paths[0].Checks) != 1 || g.Paths[0].Checks[0].Span.Line != want {
				t.Errorf("%s %s: expected only check on line %d, got %d paths", ext, tc.expr, want, len(g.Paths))
			}
		}
	}
}
