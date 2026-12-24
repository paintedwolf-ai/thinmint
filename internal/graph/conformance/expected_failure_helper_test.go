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

func TestFailureTypesPreserved(t *testing.T) {
	t.Parallel()
	prod := `def nested_guard(bad):
    if bad:
        raise ValueError("nested")
    return 1

def sibling_guard(bad):
    if not bad:
        return 1
    raise ValueError("sibling")
`
	files := map[string]string{
		"prod.py": prod,
		"test_types.py": `import pytest
from prod import nested_guard, sibling_guard

def test_case():
    with pytest.raises(ValueError):
        nested_guard(False)
        sibling_guard(False)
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
		}
	}
	if !seen["nested_guard"] || !seen["sibling_guard"] {
		t.Fatalf("expected both nested_guard and sibling_guard operations, got %v", seen)
	}
}

func TestParameterizedRowChecksT409(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	cases := []struct {
		name    string
		surface string
		files   map[string]string
		want    string
	}{
		{
			name:    "python parametrize rows protecting opposite branches clear T409",
			surface: "py",
			files: map[string]string{
				"prod.py": "def classify(x):\n    return x\n",
				"test_rows.py": `import pytest
from prod import classify

@pytest.mark.parametrize("kind,want", [("a", 1), ("b", 2)])
def test_branches(kind, want):
    out = classify(want)
    if kind == "a":
        assert out == 1
    else:
        assert out == 2
`,
			},
			want: "clear",
		},
		{
			name:    "python parametrize check dead on all rows matches T409",
			surface: "py",
			files: map[string]string{
				"prod.py": "def classify(x):\n    return x\n",
				"test_rows.py": `import pytest
from prod import classify

@pytest.mark.parametrize("kind,want", [("a", 1), ("b", 2)])
def test_always_dead(kind, want):
    out = classify(want)
    assert out == want
    return
    assert out == 999
`,
			},
			want: "match",
		},
		{
			name:    "python parametrize with unknown dynamic rows clears branch checks",
			surface: "py",
			files: map[string]string{
				"prod.py": "def classify(x):\n    return x\n",
				"test_rows.py": `import pytest
from prod import classify
from external import dynamic_rows

@pytest.mark.parametrize("kind,want", dynamic_rows())
def test_unknown_rows(kind, want):
    out = classify(want)
    if kind == "a":
        assert out == 1
    else:
        assert out == 2
`,
			},
			want: "clear",
		},
		{
			name:    "go table-driven subtests protecting opposite branches clear T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample.go": `package sample

import "errors"

func parse(bad bool) (int, error) {
	if bad {
		return 0, errors.New("bad")
	}
	return 7, nil
}
`,
				"sample_test.go": `package sample

import "testing"

func TestTable(t *testing.T) {
	cases := []struct {
		name    string
		bad     bool
		want    int
		wantErr bool
	}{
		{name: "err", bad: true, wantErr: true},
		{name: "ok", bad: false, want: 7, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parse(tc.bad)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
}
`,
			},
			want: "clear",
		},
		{
			name:    "go table-driven subtest with check dead on all rows matches T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample.go": `package sample

func calc(x int) int { return x }
`,
				"sample_test.go": `package sample

import "testing"

func TestTableDead(t *testing.T) {
	cases := []struct {
		name string
		in   int
	}{
		{name: "one", in: 1},
		{name: "two", in: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := calc(tc.in)
			if got != tc.in {
				t.Fatal(got)
			}
			return
			if got != 999 {
				t.Fatal("dead")
			}
		})
	}
}
`,
			},
			want: "match",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, detail, r := answer(plan, pair{Surface: tc.surface, Rule: "T409"}, &pairCase{Expect: []string{tc.want}, files: tc.files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}
}
