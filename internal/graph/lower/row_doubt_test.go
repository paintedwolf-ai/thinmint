package lower_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestRowSlotReplacementDoubt(t *testing.T) {
	t.Parallel()
	const imp = "import {test} from 'vitest'\n"

	// Passing the row container may replace any slot (constant, negative number,
	// object) or push an extra value for a missing parameter.
	tests := lowerSource(t, map[string]string{
		"a.test.ts": imp + `const LIMIT = 3
const cases = [[LIMIT, {v: 1}]]
change(cases[0])
test.each(cases)('x', (limit, obj, extra) => {})
`,
	})
	if len(tests) != 1 || len(tests[0].Parameters) != 3 {
		t.Fatalf("row passed: got %d tests, params=%v", len(tests), tests)
	}
	for i, name := range []string{"limit", "obj", "extra"} {
		if !tests[0].Parameters[i].Value.Unknown {
			t.Errorf("row passed param %d (%s): expected Unknown=true, got %+v", i, name, tests[0].Parameters[i].Value)
		}
	}

	// Same with a negative number expression in slot 0.
	tests = lowerSource(t, map[string]string{
		"a.test.ts": imp + `const cases = [[-1, {v: 1}]]
change(cases[0])
test.each(cases)('x', (n, obj, extra) => {})
`,
	})
	if len(tests) != 1 || len(tests[0].Parameters) != 3 {
		t.Fatalf("neg row passed: got %d tests, params=%v", len(tests), tests)
	}
	for i, name := range []string{"n", "obj", "extra"} {
		if !tests[0].Parameters[i].Value.Unknown {
			t.Errorf("neg row passed param %d (%s): expected Unknown=true, got %+v", i, name, tests[0].Parameters[i].Value)
		}
	}

	// Passing only cell 1 leaves LIMIT and -1 in cell 0 known.
	for name, first := range map[string]string{
		"named constant":  "LIMIT",
		"negative number": "-1",
	} {
		tests = lowerSource(t, map[string]string{
			"a.test.ts": imp + "const LIMIT = 3\nconst cases = [[" + first + ", {v: 1}]]\nchange(cases[0][1])\ntest.each(cases)('x', (first, obj) => {})\n",
		})
		if len(tests) != 1 || len(tests[0].Parameters) != 2 {
			t.Fatalf("%s cell1 passed: got %d tests", name, len(tests))
		}
		if tests[0].Parameters[0].Value.Unknown {
			t.Errorf("%s cell1 passed: expected slot 0 to stay known, got Unknown=true", name)
		}
	}
}

func TestNestedPartDoubtOnFreshLiteralInSubtest(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"direct": `test.each(cases)("x", (row) => {
  expect(row.inner.v).toBe(1)
  expect(row.safe).toBe(2)
})`,
		"wrapped": `test("wrap", () => {
  test.each(cases)("x", (row) => {
    expect(row.inner.v).toBe(1)
    expect(row.safe).toBe(2)
  })
})`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tests := lowerSource(t, map[string]string{
				"a.test.ts": `import {test, expect} from "vitest"
const cases = [{inner: {v: 1}, safe: 2}, {inner: {v: 3}, safe: 4}]
change(cases[0].inner)
` + body + "\n",
			})
			wantTotal := 2
			if name == "wrapped" {
				wantTotal = 3
			}
			if len(tests) != wantTotal {
				t.Fatalf("got %d total tests, want %d: %+v", len(tests), wantTotal, tests)
			}
			var rows []*graph.Test
			for _, x := range tests {
				if x.Name == "wrap" {
					continue
				}
				if len(x.Checks) != 2 {
					t.Fatalf("row test %q has %d checks, want 2", x.Name, len(x.Checks))
				}
				rows = append(rows, x)
			}
			if len(rows) != 2 {
				t.Fatalf("got %d row tests, want 2", len(rows))
			}
			// Row 0: nested part row.inner.v was mutated -> must not resolve to literal 1,
			// while untouched sibling row.safe stays known (2).
			if op := rows[0].Checks[0].Operands[0]; op.Kind == "number" || op.Raw == "1" {
				t.Errorf("row 0 mutated nested part row.inner.v stayed known literal (kind=%q raw=%q unknown=%v)", op.Kind, op.Raw, op.Unknown)
			}
			if op := rows[0].Checks[1].Operands[0]; op.Kind != "number" || op.Unknown || op.Raw != "2" {
				t.Errorf("row 0 untouched sibling row.safe = (kind=%q raw=%q unknown=%v), want number 2 known", op.Kind, op.Raw, op.Unknown)
			}
			// Row 1: unaffected neighbor keeps both inner.v (3) and safe (4) known.
			if op := rows[1].Checks[0].Operands[0]; op.Kind != "number" || op.Unknown || op.Raw != "3" {
				t.Errorf("row 1 unaffected row.inner.v = (kind=%q raw=%q unknown=%v), want number 3 known", op.Kind, op.Raw, op.Unknown)
			}
			if op := rows[1].Checks[1].Operands[0]; op.Kind != "number" || op.Unknown || op.Raw != "4" {
				t.Errorf("row 1 unaffected row.safe = (kind=%q raw=%q unknown=%v), want number 4 known", op.Kind, op.Raw, op.Unknown)
			}
		})
	}
}

func TestTwoMutatedPartsKeepUntouchedThirdField(t *testing.T) {
	t.Parallel()
	tests := lowerSource(t, map[string]string{
		"a.test.ts": `import {test, expect} from "vitest"
const cases = [{first: {a: 1}, second: {b: 2}, safe: 3}]
change(cases[0].first)
change(cases[0].second)
test.each(cases)("x", (row) => {
  expect(row.first.a).toBe(1)
  expect(row.second.b).toBe(2)
  expect(row.safe).toBe(3)
})
`,
	})
	if len(tests) != 1 || len(tests[0].Checks) != 3 {
		t.Fatalf("got %d tests, checks=%d", len(tests), len(tests[0].Checks))
	}
	if op := tests[0].Checks[0].Operands[0]; op.Kind == "number" || op.Raw == "1" {
		t.Errorf("first mutated part stayed known literal: kind=%q raw=%q unknown=%v", op.Kind, op.Raw, op.Unknown)
	}
	if op := tests[0].Checks[1].Operands[0]; op.Kind == "number" || op.Raw == "2" {
		t.Errorf("second mutated part stayed known literal: kind=%q raw=%q unknown=%v", op.Kind, op.Raw, op.Unknown)
	}
	if op := tests[0].Checks[2].Operands[0]; op.Kind != "number" || op.Unknown || op.Raw != "3" {
		t.Errorf("untouched third field row.safe = (kind=%q raw=%q unknown=%v), want number 3 known", op.Kind, op.Raw, op.Unknown)
	}
}

func TestLateEvaluatedStoredTableCells(t *testing.T) {
	t.Parallel()
	const wantReason = "the value computed while registering a row is not known"
	var hasUnknown func(*graph.Value) bool
	hasUnknown = func(v *graph.Value) bool {
		if v == nil {
			return false
		}
		if v.Unknown {
			return true
		}
		return slices.ContainsFunc(v.Args, hasUnknown)
	}

	// Go: total(n) in a stored table must not be evaluated with the later n = 2
	// or recorded as a call made by the subtest; literal row stays known.
	for _, v := range []struct {
		name, before, after string
	}{
		{"before", "\tn = 2\n", ""},
		{"after", "", "\tn = 2\n"},
		{"absent", "", ""},
	} {
		src := "package shop\nimport \"testing\"\nfunc total(n int) int { return n + 1 }\nfunc TestT(t *testing.T) {\n\tn := 1\n" +
			v.before +
			"\tcases := []struct{ in, most int }{{in: 1, most: total(n)}, {in: 2, most: 8}}\n" +
			v.after +
			"\tfor _, tc := range cases {\n\t\tt.Run(\"one\", func(t *testing.T) {\n\t\t\tif total(tc.in) >= tc.most {\n\t\t\t\tt.Fatal()\n\t\t\t}\n\t\t})\n\t}\n}\n"
		tests := lowerSource(t, map[string]string{
			"a_test.go": src,
		})
		callRows, literalRows, parentCalls := 0, 0, 0
		wantParentArg := "1"
		if v.name == "before" {
			wantParentArg = "2"
		}
		for _, x := range tests {
			if x.Name == "TestT" {
				for _, op := range x.Operations {
					if op.Name == "total" && len(op.Arguments) == 1 && op.Arguments[0].Raw == wantParentArg {
						parentCalls++
					}
				}
			}
			if x.Name == "TestT/one" {
				for _, op := range x.Operations {
					if op.Name == "total" && len(op.Arguments) == 1 && !op.Arguments[0].Unknown {
						t.Errorf("go total(n) %s: subtest recorded unexpected call total(%s)", v.name, op.Arguments[0].Raw)
					}
				}
			}
			for _, ch := range x.Checks {
				if len(ch.Operands) != 2 {
					continue
				}
				inOp, mostOp := ch.Operands[0], ch.Operands[1]
				if mostOp.Kind == "number" && mostOp.Raw == "8" && !mostOp.Unknown {
					literalRows++
					continue
				}
				if hasUnknown(inOp) && hasUnknown(mostOp) {
					callRows++
					if !slices.Contains(x.Reasons, wantReason) {
						t.Errorf("go total(n) %s: missing reason %q in %q", v.name, wantReason, x.Reasons)
					}
				}
			}
		}
		if callRows != 1 || literalRows != 1 || parentCalls != 1 {
			t.Errorf("go total(n) %s: callRows=%d literalRows=%d parentCalls=%d, want 1/1/1", v.name, callRows, literalRows, parentCalls)
		}
	}

	// Go: two-row &item{v: 1}, &item{v: n} with n=2 after the table.
	// Row 1 stays known (1); row 2 is unknown with reason.
	tests := lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
type item struct{ v int }
func TestT(t *testing.T) {
	n := 1
	cases := []struct{ in *item }{{in: &item{v: 1}}, {in: &item{v: n}}}
	n = 2
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if tc.in.v != 1 {
				t.Fatal()
			}
		})
	}
}
`,
	})
	sawLost := false
	for _, x := range tests {
		if x.Name == "TestT/one" && slices.Contains(x.Reasons, "the rows of the test are not known") {
			sawLost = true
		}
		for _, ch := range x.Checks {
			for _, op := range ch.Operands {
				if !hasUnknown(op) && op.Raw == "2" {
					t.Errorf("go &item{v: n}: unexpectedly read late n=2")
				}
			}
		}
	}
	if !sawLost {
		t.Errorf("go &item two-row: expected table to be lost with rows unknown")
	}

	// Go: &items[i] (with i=1 after table) and &items[0] must be marked late/unknown,
	// while &name stays known (same variable at any time).
	tests = lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
func TestT(t *testing.T) {
	items := []int{10, 20}
	i := 0
	cases := []struct{ p *int }{{p: &items[i]}}
	i = 1
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if *tc.p != 10 {
				t.Fatal()
			}
		})
	}
}
`,
	})
	sawIdxVar := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) == 2 {
				sawIdxVar = true
				if !hasUnknown(ch.Operands[0]) {
					t.Errorf("go &items[i]: expected unknown *tc.p, got kind=%s raw=%q", ch.Operands[0].Kind, ch.Operands[0].Raw)
				}
				if !slices.Contains(x.Reasons, wantReason) {
					t.Errorf("go &items[i]: missing reason %q in %q", wantReason, x.Reasons)
				}
			}
		}
	}
	if !sawIdxVar {
		t.Errorf("go &items[i]: expected check lowered")
	}

	tests = lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
func TestT(t *testing.T) {
	items := []int{10, 20}
	cases := []struct{ p *int }{{p: &items[0]}}
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if *tc.p != 10 {
				t.Fatal()
			}
		})
	}
}
`,
	})
	sawIdxLit := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) == 2 {
				sawIdxLit = true
				if !hasUnknown(ch.Operands[0]) {
					t.Errorf("go &items[0]: expected unknown *tc.p, got kind=%s raw=%q", ch.Operands[0].Kind, ch.Operands[0].Raw)
				}
			}
		}
	}
	if !sawIdxLit {
		t.Errorf("go &items[0]: expected check lowered")
	}

	tests = lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
func TestT(t *testing.T) {
	base := 10
	cases := []struct{ p *int }{{p: &base}}
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if *tc.p != 10 {
				t.Fatal()
			}
		})
	}
}
`,
	})
	sawAddrName := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) == 2 {
				sawAddrName = true
				if hasUnknown(ch.Operands[0]) {
					t.Errorf("go &base: expected known *tc.p, got unknown (%v)", ch.Operands[0])
				}
			}
		}
	}
	if !sawAddrName {
		t.Errorf("go &base: expected check lowered")
	}

	// JS: const cases = [{most: f(n)}] with n changed after table.
	for _, v := range []struct {
		name, before, after string
	}{
		{"before", "n = 2\n", ""},
		{"after", "", "n = 2\n"},
		{"absent", "", ""},
	} {
		tests := lowerSource(t, map[string]string{
			"a.test.ts": "import {test, expect} from 'vitest'\nlet n = 1\n" +
				v.before +
				"const cases = [{most: f(n)}]\n" +
				v.after +
				"test('wrap', () => {\n  for (const tc of cases) {\n    test('one', () => {\n      expect(tc.most).toBe(1)\n    })\n  }\n})\n",
		})
		sawJSRow := false
		for _, x := range tests {
			for _, ch := range x.Checks {
				if len(ch.Operands) >= 1 && x.Name != "wrap" {
					sawJSRow = true
					if !hasUnknown(ch.Operands[0]) {
						t.Errorf("js f(n) %s: expected unknown tc.most, got kind=%s raw=%q", v.name, ch.Operands[0].Kind, ch.Operands[0].Raw)
					}
					if !slices.Contains(x.Reasons, wantReason) {
						t.Errorf("js f(n) %s: missing reason %q in %q", v.name, wantReason, x.Reasons)
					}
				}
			}
		}
		if !sawJSRow {
			t.Errorf("js f(n) %s: expected inner check lowered", v.name)
		}
	}

	// Controls from 400 section 2: pure operators, named constants, and function
	// literals in stored tables must stay known.
	tests = lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
const limit = 42
func TestT(t *testing.T) {
	cases := []struct{ neg, want, shift int; text string }{
		{neg: -1, want: limit, shift: 1 << 3, text: "a" + "b"},
	}
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if tc.neg != -1 { t.Fatal() }
			if tc.want != limit { t.Fatal() }
			if tc.shift != 8 { t.Fatal() }
			if tc.text != "ab" { t.Fatal() }
		})
	}
}
`,
	})
	checked := 0
	for _, x := range tests {
		if x.Name == "TestT/one" {
			for _, ch := range x.Checks {
				if len(ch.Operands) == 2 {
					checked++
					if ch.Operands[0].Unknown {
						t.Errorf("go control %q: expected known operand, got unknown", ch.Expr)
					}
				}
			}
		}
	}
	if checked != 4 {
		t.Errorf("go controls: expected 4 checks, got %d", checked)
	}

	tests = lowerSource(t, map[string]string{
		"a.test.ts": `import {test, expect} from 'vitest'
const cases = [{run: () => f()}]
test('wrap', () => {
  for (const tc of cases) {
    test('one', () => {
      expect(tc.run()).toBe(1)
    })
  }
})
`,
	})
	sawRun := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if x.Name != "wrap" && len(ch.Operands) >= 1 {
				sawRun = true
				if ch.Operands[0].Unknown {
					t.Errorf("js control {run: () => f()}: expected known tc.run(), got unknown")
				}
			}
		}
	}
	if !sawRun {
		t.Errorf("js control {run: () => f()}: expected inner check lowered")
	}

	// Nested test.each with a call goes through the single markLateOpaque owner.
	tests = lowerSource(t, map[string]string{
		"a.test.ts": `import {test, expect} from 'vitest'
let n = 1
const cases = [[f(n)]]
n = 2
test('wrap', () => {
  test.each(cases)('one', (v) => {
    expect(v).toBe(1)
  })
})
`,
	})
	sawNestedEach := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if x.Name != "wrap" && len(ch.Operands) >= 1 {
				sawNestedEach = true
				if !hasUnknown(ch.Operands[0]) {
					t.Errorf("nested test.each f(n): expected unknown v, got kind=%s raw=%q", ch.Operands[0].Kind, ch.Operands[0].Raw)
				}
				if !slices.Contains(x.Reasons, wantReason) {
					t.Errorf("nested test.each f(n): missing reason %q in %q", wantReason, x.Reasons)
				}
			}
		}
	}
	if !sawNestedEach {
		t.Errorf("nested test.each f(n): expected inner check lowered")
	}
}
