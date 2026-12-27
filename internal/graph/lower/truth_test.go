package lower

import (
	"fmt"
	"testing"
)

func TestConditionConversions(t *testing.T) {
	for _, tc := range []struct {
		lang, file, body, function, collection string
		converts                               bool
	}{
		{"rs", "src/lib.rs", "#[test] fn sample(){ assert!(%s); }", "|| false", "[1]", false},
		{"go", "sample_test.go", "package p\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestSample(t *testing.T){ assert.True(t, %s) }", "func() bool { return false }", "[]int{1}", false},
		{"py", "test_sample.py", "def test_sample():\n    assert %s\n", "lambda: False", "[1]", true},
		{"js", "sample.test.js", "import {test, expect} from 'vitest'; test('sample', () => expect(%s).toBeTruthy());", "() => false", "[1]", true},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			for _, subject := range []string{"0", "1", `"text"`, tc.function, tc.collection} {
				g := branchTest(t, tc.lang, tc.file, fmt.Sprintf(tc.body, subject))
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 1 {
					t.Fatalf("%s checks = %+v", subject, g.Checks)
				}
				check := g.Checks[0]
				positive := check.Kind == "constant" || check.Operands[0].AlwaysTruthy()
				if positive != (tc.converts && subject != "0") {
					t.Errorf("%s: kind %s, always truthy %t", subject, check.Kind, check.Operands[0].AlwaysTruthy())
				}
			}
		})
	}
}

func TestBooleanOnlyBranch(t *testing.T) {
	for _, tc := range []struct {
		value      string
		pass, fail bool
	}{
		{"true", true, false}, {"false", false, true},
		{"!false", true, false}, {"!true", false, true},
		{"1 == 1", true, false}, {"1 > 2", false, true},
		{"1", true, true}, {"0", true, true}, {`"text"`, true, true},
		{"!0", true, true}, {`!"text"`, true, true},
	} {
		g := branchTest(t, "rs", "src/lib.rs", `#[test] fn sample(){ if `+tc.value+` {
assert!(true); } else {
assert!(false); } }`)
		seen := map[int]bool{}
		for _, path := range g.Paths {
			for _, check := range path.Checks {
				seen[check.Line] = true
			}
		}
		if seen[2] != tc.pass || seen[3] != tc.fail {
			t.Errorf("%s: reachable lines %v", tc.value, seen)
		}
	}
}

func TestShadowedAssertion(t *testing.T) {
	g := branchTest(t, "rs", "src/lib.rs", `macro_rules! assert { ($arg:expr) => { consume($arg) }; }
#[test] fn sample(){ assert!(true); }`)
	if len(g.Checks) != 0 {
		t.Errorf("shadowed macro produced %d checks", len(g.Checks))
	}
}

func TestTruthOfImportedBinding(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "entry.test." + ext
		g := lowerFiles(t, map[string]string{
			"api." + ext: `import {test} from 'vitest';
export default function service() { return false }
test('other', () => {});`,
			path: `import {test, expect} from 'vitest';
import service from './api';
test('binding', () => {
  const fn = service;
  if (fn) {
    expect(fn).toBeTruthy();
  } else {
    expect(false).toBeTruthy();
  }
});`,
		}, path)
		reached := false
		for _, path := range g.Paths {
			for _, check := range path.Checks {
				if check.Line != 6 || len(check.Operands) != 1 {
					t.Fatalf("%s: unexpected reachable check %+v", ext, check)
				}
				v := check.Operands[0]
				if !v.AlwaysTruthy() || v.TruthByConstruction() {
					t.Errorf("%s: exported function truth %+v", ext, v)
				}
				reached = true
			}
		}
		if !reached {
			t.Errorf("%s: missing check of imported function", ext)
		}
	}
}
