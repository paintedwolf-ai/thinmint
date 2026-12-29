package lower_test

import (
	"slices"
	"testing"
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

func TestLateEvaluatedStoredTableCells(t *testing.T) {
	t.Parallel()
	const wantReason = "the value computed while registering a row is not known"

	// Go: total(n) in a stored table must not be evaluated with the later n = 2
	// or recorded as a call made by the subtest; literal cells stay known.
	tests := lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
func total(n int) int { return n + 1 }
func TestT(t *testing.T) {
	n := 1
	cases := []struct{ in, most int }{{in: 1, most: total(n)}, {in: 2, most: 8}}
	n = 2
	for _, tc := range cases {
		t.Run("one", func(t *testing.T) {
			if total(tc.in) >= tc.most {
				t.Fatal()
			}
		})
	}
}
`,
	})
	sawCallRow, sawLiteralRow := false, false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) != 2 {
				continue
			}
			inOp, mostOp := ch.Operands[0], ch.Operands[1]
			if len(inOp.Args) != 1 {
				continue
			}
			switch inOp.Args[0].Raw {
			case "1":
				sawCallRow = true
				if !mostOp.Unknown {
					t.Errorf("go total(n): expected unknown most, got kind=%s raw=%q", mostOp.Kind, mostOp.Raw)
				}
				if !slices.Contains(x.Reasons, wantReason) {
					t.Errorf("go total(n): missing reason %q in %q", wantReason, x.Reasons)
				}
			case "2":
				sawLiteralRow = true
				if mostOp.Unknown || mostOp.Raw != "8" {
					t.Errorf("go literal row: expected known 8, got kind=%s raw=%q unknown=%v", mostOp.Kind, mostOp.Raw, mostOp.Unknown)
				}
			}
		}
	}
	if !sawCallRow || !sawLiteralRow {
		t.Fatalf("go total(n): expected both rows lowered, sawCall=%v sawLiteral=%v", sawCallRow, sawLiteralRow)
	}

	// Go: &item{v: n} in a stored table must not read the later n = 2.
	tests = lowerSource(t, map[string]string{
		"a_test.go": `package shop
import "testing"
type item struct{ v int }
func TestT(t *testing.T) {
	n := 1
	cases := []struct{ in *item }{{in: &item{v: n}}}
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
	sawPtrRow := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) == 2 {
				sawPtrRow = true
				if !ch.Operands[0].Unknown {
					t.Errorf("go &item{v: n}: expected unknown tc.in.v, got kind=%s raw=%q", ch.Operands[0].Kind, ch.Operands[0].Raw)
				}
				if !slices.Contains(x.Reasons, wantReason) {
					t.Errorf("go &item{v: n}: missing reason %q in %q", wantReason, x.Reasons)
				}
			}
		}
	}
	if !sawPtrRow {
		t.Fatalf("go &item{v: n}: expected check lowered")
	}

	// JS: const cases = [{most: f(n)}] with n changed after table.
	tests = lowerSource(t, map[string]string{
		"a.test.ts": `import {test, expect} from 'vitest'
let n = 1
const cases = [{most: f(n)}]
n = 2
test('wrap', () => {
  for (const tc of cases) {
    test('one', () => {
      expect(tc.most).toBe(1)
    })
  }
})
`,
	})
	sawJSRow := false
	for _, x := range tests {
		for _, ch := range x.Checks {
			if len(ch.Operands) >= 1 && x.Name != "wrap" {
				sawJSRow = true
				if !ch.Operands[0].Unknown {
					t.Errorf("js f(n): expected unknown tc.most, got kind=%s raw=%q", ch.Operands[0].Kind, ch.Operands[0].Raw)
				}
				if !slices.Contains(x.Reasons, wantReason) {
					t.Errorf("js f(n): missing reason %q in %q", wantReason, x.Reasons)
				}
			}
		}
	}
	if !sawJSRow {
		t.Fatalf("js f(n): expected inner check lowered")
	}
}
