package conformance_test

import "testing"

func TestSharedHelperUnwindingT409(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	prod := `def run(bad):
    if bad:
        raise ValueError("bad")
    return "ok"
`
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "shared helper called inside assertRaises clears T409",
			src: `import unittest
from prod import run

class TestCLI(unittest.TestCase):
    def assert_outputs(self, bad, expected):
        out = run(bad)
        self.assertEqual(out, expected)

    def test_error_case(self):
        with self.assertRaises(ValueError):
            self.assert_outputs(True, "ok")
`,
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

func TestConditionalFailureSummaryT627(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	prod := `def fail_a():
    raise ValueError("a")

def fail_b():
    raise ValueError("b")

def make_field(default=None, factory=None):
    if default is not None and factory is not None:
        raise ValueError("cannot set both")
    return (default, factory)
`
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
			name: "two calls to conditional-raising helper withhold T627 as unknown",
			src: `import pytest
from prod import make_field

def test_two_conditional():
    with pytest.raises(ValueError):
        a = make_field(default=1)
        b = make_field(default=2)
`,
			want: "unknown",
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
