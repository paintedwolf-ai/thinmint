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
		{"assert.notDeepStrictEqual(+1n, 1)", false, true},
		// For unmodeled conversions and derived values require the real
		// route to survive, without requiring a spurious alternative.
		{"assert.equal(1n, 1)", true, false},
		{"const a = 1n; assert.deepStrictEqual(a, 1)", false, false},
		{"assert.deepStrictEqual(1n + 0n, 1)", false, false},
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

func TestScalarIdentityPaths(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, check := range []string{"expect(1.0).toBe(1)", "expect(0x1).toBe(1)", "expect(9007199254740993).toBe(9007199254740992)"} {
			g := branchTest(t, ext, "value.test."+ext, "test('value', () => { "+check+"; expect(read()).toBe(3) })")
			if len(g.Checks) != 2 || g.Checks[0].Kind != "identity" || g.Checks[0].Variant != "always_true" ||
				g.Checks[1].Kind != "identity" || g.Checks[1].Variant != "same_value" {
				t.Errorf("%s %s: expected literal agreement then a reachable identity check", ext, check)
			}
		}
	}
}

func TestScalarIdentityNeedsMatcherSemantics(t *testing.T) {
	for _, tc := range []struct{ surface, file, source string }{
		{"go", "value_test.go", `package p
import "testing"
import "github.com/stretchr/testify/assert"
func TestValue(t *testing.T) { assert.Same(t, true, true) }`},
		{"py", "test_value.py", `import unittest
class Values(unittest.TestCase):
    def test_value(self):
        self.assertIs(1001, 1001)`},
	} {
		g := branchTest(t, tc.surface, tc.file, tc.source)
		if len(g.Checks) != 1 || g.Checks[0].Kind != "identity" || g.Checks[0].Variant != "" {
			t.Errorf("%s: identity must not become scalar equality", tc.surface)
		}
	}
}

func TestTypeTestDoesNotCompareReferences(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		g := branchTest(t, ext, "value.test."+ext, `test("type", () => {
    const v = read()
    expect(v instanceof Error).toBeTruthy()
    expect(v === "ok").toBeTruthy()
})`)
		if len(g.Checks) != 2 || g.Checks[0].Kind != "truthy" || len(g.Checks[0].Operands) != 1 ||
			g.Checks[1].Kind != "identity" || len(g.Checks[1].Operands) != 2 {
			t.Errorf("%s: expected unary type check and binary identity, got %+v", ext, g.Checks)
		}
	}
	g := branchTest(t, "py", "test_value.py", "def test_ref():\n    assert read() is sentinel\n")
	if len(g.Checks) != 1 || g.Checks[0].Kind != "identity" || len(g.Checks[0].Operands) != 2 {
		t.Fatal("reference comparison lost its two operands")
	}
}

func TestNumericSignCompletion(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		read := func(body string) string {
			return "import assert from 'node:assert'\ntest('value', () => { " + body + " })"
		}
		for _, body := range []string{
			"expect(+1n).toBeTruthy()",
			"assert.ok(+0n || true)",
			"assert.ok(true && +1n)",
			"const x = 1n; assert.ok(+x || true)",
			"assert.ok(+(-1n) || true)",
			"assert.ok((true && +1n) || true)",
		} {
			g := branchTest(t, ext, "value.test."+ext, read(body))
			if len(g.Paths) != 1 || !g.Paths[0].HasExit("throw") || len(g.Paths[0].Checks) != 0 || g.IsPathSuccessful(g.Paths[0]) {
				t.Errorf("%s %s: expected only an escaping conversion failure before the check", ext, body)
			}
			if len(g.Checks) != 1 || g.Checks[0].Kind == "constant" {
				t.Errorf("%s %s: the stated check has no constant result", ext, body)
			}
		}
		for _, expr := range []string{"-1n", "+1", "true || +1n"} {
			g := branchTest(t, ext, "value.test."+ext, read("assert.ok("+expr+")"))
			if len(g.Checks) != 1 || g.Checks[0].Kind != "constant" || len(g.Paths) != 1 || !g.IsPathSuccessful(g.Paths[0]) || len(g.Exits) != 0 {
				t.Errorf("%s %s: expected a successful constant check", ext, expr)
			}
		}
		g := branchTest(t, ext, "value.test."+ext, read("if (+1n) {assert.ok(true)}; assert.ok(true)"))
		if len(g.Checks) != 2 || len(g.Paths) != 1 || !g.Paths[0].HasExit("throw") || len(g.Paths[0].Checks) != 0 {
			t.Errorf("%s: both stated checks must be unreachable after the rejected guard", ext)
		}
		g = branchTest(t, ext, "value.test."+ext, read("assert.ok(read() || +1n)"))
		var checked, escaped bool
		for _, p := range g.Paths {
			checked = checked || g.IsPathSuccessful(p) && len(p.Checks) == 1
			escaped = escaped || p.HasExit("throw") && len(p.Checks) == 0
		}
		if len(g.Checks) != 1 || g.Checks[0].Kind == "constant" || !checked || !escaped {
			t.Errorf("%s: expected a checked bypass and an unchecked throw", ext)
		}
		g = branchTest(t, ext, "value.test."+ext, read(`try { assert.ok(+1n) }
catch(e) { assert.ok(true) }
finally { assert.ok(true) }`))
		if len(g.Paths) != 1 || !g.Paths[0].HasCaughtFailure() || len(g.Paths[0].Checks) != 2 || g.Paths[0].Checks[0].Span.Line != 3 || g.Paths[0].Checks[1].Span.Line != 4 {
			t.Errorf("%s: expected only the catch and finally checks on a handled path", ext)
		}
		g = branchTest(t, ext, "value.test."+ext, read("const x = 1n; { const x = read(); assert.ok(+x) }"))
		if len(g.Checks) != 1 || g.Checks[0].Kind == "constant" {
			t.Errorf("%s: a shadowed operand must allow an unresolved check", ext)
		}
	}
}
