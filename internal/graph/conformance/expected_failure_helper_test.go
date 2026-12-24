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
			name:    "python 12-row parametrize protecting opposite branches clears T409",
			surface: "py",
			files: map[string]string{
				"prod.py": "def classify(x):\n    return x\n",
				"test_rows.py": `import pytest
from prod import classify

@pytest.mark.parametrize(
    "kind,want",
    [
        ("a", 1), ("b", 2), ("a", 3), ("b", 4),
        ("a", 5), ("b", 6), ("a", 7), ("b", 8),
        ("a", 9), ("b", 10), ("a", 11), ("b", 12),
    ],
)
def test_branches(kind, want):
    out = classify(want)
    if kind == "a":
        assert out == want
    else:
        assert out > 0
`,
			},
			want: "clear",
		},
		{
			name:    "python parametrize with uninvoked nested check declines T409 on parameterized rows",
			surface: "py",
			files: map[string]string{
				"prod.py": "def classify(x):\n    return x\n",
				"test_rows.py": `import pytest
from prod import classify

@pytest.mark.parametrize("kind,want", [("a", 1), ("b", 2)])
def test_uninvoked_in_param(kind, want):
    out = classify(want)
    def unused():
        assert out == 999
    assert out == want
`,
			},
			want: "clear",
		},
		{
			name:    "python parametrize with unknown dynamic rows withholds T409 as unknown",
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
			want: "unknown",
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
			name:    "non-parameterized test with dead check after return matches T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample.go": `package sample

func calc(x int) int { return x }
`,
				"sample_test.go": `package sample

import "testing"

func TestDeadAfterReturn(t *testing.T) {
	got := calc(1)
	if got != 1 {
		t.Fatal(got)
	}
	return
	if got != 999 {
		t.Fatal("dead")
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

func TestEscapedCallableChecksT409(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)

	cases := []struct {
		name    string
		surface string
		files   map[string]string
		want    string
	}{
		{
			name:    "decorated callback with context block before assert withholds T409",
			surface: "py",
			files: map[string]string{
				"test_cb.py": `
def test_registered_handler(app, client, ctx):
    @app.route("/")
    def index():
        with ctx:
            pass
        assert app.ready is not None
        return ""

    res = client.get("/")
    assert res == ""
`,
			},
			want: "unknown",
		},
		{
			name:    "callable assigned to mock side_effect withholds T409",
			surface: "py",
			files: map[string]string{
				"test_mock.py": `
from unittest import mock

def test_side_effect(target):
    m = mock.MagicMock()

    def impl(x):
        if x is ValueError:
            raise x
        return x

    m.side_effect = impl
    res = target(m)
    assert res == 1
`,
			},
			want: "unknown",
		},
		{
			name:    "callable passed via SimpleNamespace keyword withholds T409",
			surface: "py",
			files: map[string]string{
				"test_ns.py": `
from types import SimpleNamespace

def test_namespace_callback(run):
    def hover(x):
        assert x > 0
        return x

    page = SimpleNamespace(hover=hover)
    res = run(page)
    assert res == 1
`,
			},
			want: "unknown",
		},
		{
			name:    "unescaped undecorated local function still matches T409",
			surface: "py",
			files: map[string]string{
				"test_unused.py": `
def test_unused():
    def never_called(x):
        assert x == 1

    assert 1 + 1 == 2
`,
			},
			want: "match",
		},
		{
			name:    "go callback stored in map at dynamic key via helper withholds T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample_test.go": `package sample

import "testing"

type router struct {
	handlers map[string]func(int)
}

func newRouter() *router {
	return &router{handlers: map[string]func(int){}}
}

func (r *router) on(method, path string, fn func(int)) *router {
	key := method + " " + path
	r.handlers[key] = fn
	return r
}

func runClient(r *router) int

func TestDynamicMapHandler(t *testing.T) {
	r := newRouter().on("POST", "/graphql", func(n int) {
		if n != 1 {
			t.Fatalf("got %d", n)
		}
	})
	if got := runClient(r); got != 1 {
		t.Fatalf("got %d", got)
	}
}
`,
			},
			want: "unknown",
		},
		{
			name:    "go callback stored in global map and restored before test end withholds T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample_test.go": `package sample

import "testing"

var resolvers = map[string]func(int){}

func invokeResolver(name string, n int) int

func TestGlobalMapResolverRestored(t *testing.T) {
	orig := resolvers["repo"]
	resolvers["repo"] = func(n int) {
		if n != 1 {
			t.Fatalf("got %d", n)
		}
	}
	if got := invokeResolver("repo", 1); got != 1 {
		t.Fatalf("got %d", got)
	}
	resolvers["repo"] = orig
}
`,
			},
			want: "unknown",
		},
		{
			name:    "go unescaped local closure still matches T409",
			surface: "go",
			files: map[string]string{
				"go.mod": "module example.com/sample\n",
				"sample_test.go": `package sample

import "testing"

func TestUnescapedClosure(t *testing.T) {
	unused := func(n int) {
		if n != 1 {
			t.Fatalf("got %d", n)
		}
	}
	_ = unused
	if 1+1 != 2 {
		t.Fatal("math")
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

func TestExitWithinCheckT409(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)

	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "assert calling raising function directly inside pytest.raises clears T409",
			files: map[string]string{
				"markup.py": `
def render(s):
    if "[/]" in s:
        raise ValueError("bad markup")
    return s
`,
				"test_markup.py": `
import pytest
from markup import render

def test_markup_error():
    with pytest.raises(ValueError):
        assert render("foo[/]")
`,
			},
			want: "clear",
		},
		{
			name: "assert calling unconditionally raising function inside pytest.raises clears T409",
			files: map[string]string{
				"markup.py": `
def render_bad(s):
    raise ValueError("bad markup")
`,
				"test_markup.py": `
import pytest
from markup import render_bad

def test_markup_error():
    with pytest.raises(ValueError):
        assert render_bad("foo[/]")
`,
			},
			want: "clear",
		},
		{
			name: "separate assert after raising call inside pytest.raises still matches T409",
			files: map[string]string{
				"markup.py": `
def render(s):
    if "[/]" in s:
        raise ValueError("bad markup")
    return s
`,
				"test_markup.py": `
import pytest
from markup import render

def test_markup_error():
    with pytest.raises(ValueError):
        res = render("foo[/]")
        assert res
`,
			},
			want: "match",
		},
		{
			name: "follow-up assert on next line after assert render still matches T409",
			files: map[string]string{
				"markup.py": `
def render(s):
    if "[/]" in s:
        raise ValueError("bad markup")
    return s
`,
				"test_markup.py": `
import pytest
from markup import render

def test_markup_error():
    x = 1
    with pytest.raises(ValueError):
        assert render("foo[/]")
        assert x == 1
`,
			},
			want: "match",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, detail, r := answer(plan, pair{Surface: "py", Rule: "T409"}, &pairCase{Expect: []string{tc.want}, files: tc.files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}
}

func TestRepeatedHelperMixedCallsT409(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)

	const prod = `
def fetch(path):
    if path == "/none":
        return {}
    return {"Vary": ["Cookie"]}
`

	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "mixed calls in forward order (truthy then None) clear T409",
			files: map[string]string{
				"app.py": prod,
				"test_vary.py": `
from app import fetch

def test_vary_forward():
    def expect(path, header_value="Cookie"):
        headers = fetch(path)
        if header_value:
            assert len(headers["Vary"]) == 1
            assert headers["Vary"][0] == header_value
            return
        assert "Vary" not in headers

    expect("/set")
    expect("/get")
    expect("/none", None)
`,
			},
			want: "clear",
		},
		{
			name: "mixed calls in reverse order (None then truthy) clear T409",
			files: map[string]string{
				"app.py": prod,
				"test_vary.py": `
from app import fetch

def test_vary_reverse():
    def expect(path, header_value="Cookie"):
        headers = fetch(path)
        if header_value:
            assert len(headers["Vary"]) == 1
            assert headers["Vary"][0] == header_value
            return
        assert "Vary" not in headers

    expect("/none", None)
    expect("/set")
    expect("/get")
`,
			},
			want: "clear",
		},
		{
			name: "truly unreferenced local helper alongside repeated sibling helper still matches T409",
			files: map[string]string{
				"app.py": prod,
				"test_vary.py": `
from app import fetch

def test_unreferenced_sibling_helper():
    def check_legacy():
        headers = fetch("/none")
        assert "Vary" not in headers

    def check_current():
        headers = fetch("/set")
        assert len(headers["Vary"]) == 1

    check_current()
    check_current()
`,
			},
			want: "match",
		},
		{
			name: "truly unreferenced local helper withholds T409 under unrelated autouse conftest unknown",
			files: map[string]string{
				"app.py": prod,
				"conftest.py": `
import pytest

@pytest.fixture(autouse=True)
def add_env(doctest_namespace):
    doctest_namespace["ready"] = True
`,
				"test_vary.py": `
from app import fetch

def test_unreferenced_with_conftest():
    def check_legacy():
        headers = fetch("/none")
        assert "Vary" not in headers

    def check_current():
        headers = fetch("/set")
        assert len(headers["Vary"]) == 1

    check_current()
    check_current()
`,
			},
			want: "unknown",
		},
		{
			name: "dead check after return in repeated helper withholds T409 under autouse conftest unknown",
			files: map[string]string{
				"app.py": prod,
				"conftest.py": `
import pytest

@pytest.fixture(autouse=True)
def add_env(doctest_namespace):
    doctest_namespace["ready"] = True
`,
				"test_vary.py": `
from app import fetch

def test_dead_after_return_with_conftest():
    def expect(path):
        headers = fetch(path)
        assert "Vary" in headers
        return
        assert headers["Vary"] == ["Cookie"]

    expect("/set")
    expect("/get")
`,
			},
			want: "unknown",
		},
		{
			name: "skipped test with unreferenced local helper clears T409",
			files: map[string]string{
				"app.py": prod,
				"test_vary.py": `
import pytest
from app import fetch

def test_skipped_unreferenced():
    pytest.skip("disabled")
    def check_legacy():
        headers = fetch("/none")
        assert "Vary" not in headers

    assert fetch("/set")["Vary"] == ["Cookie"]

def test_other_live():
    assert fetch("/set")["Vary"] == ["Cookie"]
`,
			},
			want: "clear",
		},
		{
			name: "dead check after return in repeated helper still matches T409",
			files: map[string]string{
				"app.py": prod,
				"test_vary.py": `
from app import fetch

def test_vary_dead_after_return():
    def expect(path):
        headers = fetch(path)
        assert "Vary" in headers
        return
        assert headers["Vary"] == ["Cookie"]

    expect("/set")
    expect("/get")
`,
			},
			want: "match",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, detail, r := answer(plan, pair{Surface: "py", Rule: "T409"}, &pairCase{Expect: []string{tc.want}, files: tc.files})
			if got != tc.want {
				t.Errorf("got %s, want %s: %s [%s]", got, tc.want, detail, r.reasons())
			}
		})
	}
}
