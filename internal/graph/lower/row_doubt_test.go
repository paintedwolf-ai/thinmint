package lower_test

import "testing"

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
