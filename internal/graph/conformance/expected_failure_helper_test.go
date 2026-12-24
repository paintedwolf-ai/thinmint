package conformance_test

import (
	"slices"
	"testing"
)

func TestHelperUnderExpectedFailure(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	prod := `def run(bad):
    if bad:
        raise ValueError("bad")
    return "ok"
`
	helperUnderRaises := `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def assert_outputs(self, bad, expected):
        out = run(bad)
        self.assertEqual(out, expected)

    def test_error_case(self):
        with self.assertRaises(ValueError):
            self.assert_outputs(True, "ok")
`
	t.Run("ExitPrecedes remains truthful while T409 declines to fire", func(t *testing.T) {
		files := map[string]string{
			"prod.py":     prod,
			"test_cli.py": helperUnderRaises,
		}
		r, err := readCore(files)
		if err != nil {
			t.Fatal(err)
		}
		tests := r.tests["test_cli.py"]
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		gt := tests[0]
		foundPrecedes := false
		for _, p := range gt.Paths {
			for _, ex := range p.Exits {
				for _, c := range gt.Checks {
					if c.Kind == "equal" && gt.ExitPrecedes(ex, c) {
						foundPrecedes = true
					}
				}
			}
		}
		if !foundPrecedes {
			t.Fatal("expected ExitPrecedes(ex, equalCheck) to remain true in the graph")
		}
		got, detail, _ := answer(plan, pair{Surface: "py", Rule: "T409"}, &pairCase{Expect: []string{"clear"}, files: files})
		if got != "clear" {
			t.Errorf("got %s, want clear: %s", got, detail)
		}
	})

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "shared helper called inside assertRaises clears T409",
			src:  helperUnderRaises,
			want: "clear",
		},
		{
			name: "check directly inside assertRaises after raising call matches T409",
			src: `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def test_dead_direct(self):
        with self.assertRaises(ValueError):
            out = run(True)
            self.assertEqual(out, "ok")
`,
			want: "match",
		},
		{
			name: "assertRaises inside helper with dead check after raising call matches T409",
			src: `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def helper_with_raises(self):
        with self.assertRaises(ValueError):
            out = run(True)
            self.assertEqual(out, "ok")

    def test_calls_helper(self):
        self.helper_with_raises()
`,
			want: "match",
		},
		{
			name: "dead check after return inside shared helper called normally matches T409",
			src: `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def assert_outputs(self, bad, expected):
        out = run(bad)
        return
        self.assertEqual(out, expected)

    def test_normal_case(self):
        self.assert_outputs(False, "ok")
`,
			want: "match",
		},
		{
			name: "dead check after return inside shared helper under assertRaises still matches T409",
			src: `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def assert_outputs(self, bad, expected):
        out = run(bad)
        return
        self.assertEqual(out, expected)

    def test_error_case(self):
        with self.assertRaises(ValueError):
            self.assert_outputs(True, "ok")
`,
			want: "match",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.py":     prod,
				"test_cli.py": tc.src,
			}
			got, detail, r := answer(plan, pair{Surface: "py", Rule: "T409"}, &pairCase{Expect: []string{tc.want}, files: files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}
}

func TestExpectedFailureAmbiguity(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	prod := `def fail_a():
    raise ValueError("a")

def fail_b():
    raise ValueError("b")

def nested_guard(bad):
    if bad:
        raise ValueError("nested")
    return 1

def sibling_guard(bad):
    if not bad:
        return 1
    raise ValueError("sibling")
`
	t.Run("failure type facts are preserved on conditional and sibling-guarded callees", func(t *testing.T) {
		files := map[string]string{
			"prod.py": prod,
			"test_types.py": `import pytest
from prod import nested_guard, sibling_guard, fail_b

def test_case():
    with pytest.raises(ValueError):
        nested_guard(False)
        sibling_guard(False)
        fail_b()
`,
		}
		r, err := readCore(files)
		if err != nil {
			t.Fatal(err)
		}
		gt := r.tests["test_types.py"][0]
		seen := map[string]bool{}
		for _, op := range gt.Operations {
			if op.Name == "nested_guard" || op.Name == "sibling_guard" {
				seen[op.Name] = true
				if !slices.Contains(op.FailureTypes, "builtins.ValueError") {
					t.Errorf("%s: FailureTypes=%v, want builtins.ValueError preserved", op.Name, op.FailureTypes)
				}
				if op.AlwaysThrows {
					t.Errorf("%s: AlwaysThrows=true, want false", op.Name)
				}
			}
		}
		if !seen["nested_guard"] || !seen["sibling_guard"] {
			t.Fatalf("expected both nested_guard and sibling_guard operations, got %v", seen)
		}
	})

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "two unconditional raising operations in branches match T627",
			src: `import os
import pytest
from prod import fail_a, fail_b

def test_two_unconditional():
    with pytest.raises(ValueError):
        if os.environ.get("MODE"):
            fail_a()
        else:
            fail_b()
`,
			want: "match",
		},
		{
			name: "nested guard on fixed good input before failure site withholds T627",
			src: `import pytest
from prod import nested_guard, fail_b

def test_nested_guard():
    with pytest.raises(ValueError):
        nested_guard(False)
        fail_b()
`,
			want: "unknown",
		},
		{
			name: "sibling guard on fixed good input before failure site withholds T627",
			src: `import pytest
from prod import sibling_guard, fail_b

def test_sibling_guard():
    with pytest.raises(ValueError):
        sibling_guard(False)
        fail_b()
`,
			want: "unknown",
		},
		{
			name: "independently constrained caught exception value clears T627",
			src: `import os
import pytest
from prod import fail_a, fail_b

def test_constrained_exc():
    with pytest.raises(ValueError) as exc:
        if os.environ.get("MODE"):
            fail_a()
        else:
            fail_b()
    assert str(exc.value) == "a"
`,
			want: "clear",
		},
		{
			name: "single unconditional raising operation clears T627",
			src: `import pytest
from prod import fail_a

def test_single():
    with pytest.raises(ValueError):
        fail_a()
`,
			want: "clear",
		},
		{
			name: "sequential unconditional first throw makes second call unreachable and clears T627",
			src: `import pytest
from prod import fail_a, fail_b

def test_sequential():
    with pytest.raises(ValueError):
        fail_a()
        fail_b()
`,
			want: "clear",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.py":      prod,
				"test_t627.py": tc.src,
			}
			got, detail, r := answer(plan, pair{Surface: "py", Rule: "T627"}, &pairCase{Expect: []string{tc.want}, files: files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}
}
