package lower

import "testing"

func TestNumericKindsInStrictComparisons(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			check, kind, variant string
			passes               bool
		}{
			{"expect(1n).toStrictEqual(1)", "constant", "", false},
			{"expect(1e0).toStrictEqual(0x1n)", "constant", "", false},
			{"expect(-1n).not.toStrictEqual(-1)", "constant", "always_true", true},
			{"expect(1.0).toStrictEqual(1)", "equal", "", true},
			{"expect(0x1n).toStrictEqual(1n)", "equal", "", true},
			{"expect(2n).toStrictEqual(1n)", "equal", "", false},
		} {
			g := branchTest(t, ext, "value.test."+ext, "test('value', () => { "+tc.check+" })")
			if len(g.Checks) != 1 || len(g.Paths) == 0 {
				t.Fatalf("%s %s: missing check or path", ext, tc.check)
			}
			c := g.Checks[0]
			if c.Kind != tc.kind || c.Variant != tc.variant {
				t.Errorf("%s %s: got %s %s", ext, tc.check, c.Kind, c.Variant)
			}
			for _, p := range g.Paths {
				if p.Unknown || g.IsPathSuccessful(p) != tc.passes {
					t.Errorf("%s %s: expected success %v, got %+v", ext, tc.check, tc.passes, p)
				}
			}
		}
	}
}

func TestNumericKindsCatchRouting(t *testing.T) {
	for _, tc := range []struct {
		body             string
		passes, definite bool
	}{
		{"assert.ok(util.isDeepStrictEqual(1n, 1))", false, true},
		{"assert.ok(!util.isDeepStrictEqual(1n, 1))", true, true},
		{"assert.deepStrictEqual(1, 1n)", false, true},
		{"assert.notDeepStrictEqual(1n, 1)", true, true},
		// For unmodeled conversions and derived values require the real
		// route to survive, without requiring a spurious alternative.
		{"assert.equal(1n, 1)", true, false},
		{"const a = 1n; assert.deepStrictEqual(a, 1)", false, false},
		{"assert.deepStrictEqual(1n + 0n, 1)", false, false},
		{"assert.notDeepStrictEqual(+1n, 1)", false, false},
	} {
		g := branchTest(t, "js", "value.test.js", `
import assert from 'node:assert'
import util from 'node:util'
test('value', () => {
    try { `+tc.body+` } catch (e) { assert.ok(e) }
})`)
		var completes, catches bool
		for _, p := range g.Paths {
			completes = completes || !p.HasCaughtFailure() && g.IsPathSuccessful(p)
			catches = catches || p.HasCaughtFailure()
		}
		if tc.passes && !completes || !tc.passes && !catches || tc.definite && catches && completes {
			t.Errorf("%s: normal %v, caught %v", tc.body, completes, catches)
		}
	}
}
