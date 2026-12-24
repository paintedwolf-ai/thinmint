package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func hasRule(r *engine.Report, id string) bool {
	return slices.ContainsFunc(r.Groups, func(g *engine.Group) bool {
		return slices.ContainsFunc(g.Findings, func(f engine.Finding) bool { return f.Rule.ID == id })
	})
}

// T621 requires at least one positive check on the loop element. A loop whose
// every check fails only when a forbidden element appears asserts absence and
// is satisfied by zero iterations. A loop with both a positive and a negative
// check still reports T621.
func TestT621AbsenceOnlyLoopsClearedAcrossSurfaces(t *testing.T) {
	type surface struct {
		path, tmpl, positive, absence, mixed string
	}
	surfaces := []surface{
		{
			"absence_test.go",
			"package p\nimport (\"os\"; \"strings\"; \"testing\")\nfunc fetch() []string { return os.Args[1:] }\nfunc TestLines(t *testing.T) {\n\tlines := fetch()\n\tfor _, line := range lines {\n\t\t%s\n\t}\n}\n",
			`if !strings.Contains(line, "ok") { t.Fatal() }`,
			`if strings.Contains(line, "bad") { t.Fatal() }`,
			"if strings.Contains(line, \"bad\") { t.Fatal() }\n\t\tif !strings.Contains(line, \"ok\") { t.Fatal() }",
		},
		{
			"test_absence.py",
			"import sys\ndef fetch():\n    return sys.argv[1:]\ndef test_lines():\n    lines = fetch()\n    for line in lines:\n        %s\n",
			`assert "ok" in line`,
			`assert "bad" not in line`,
			"assert \"bad\" not in line\n        assert \"ok\" in line",
		},
		{
			"absence.rs",
			"#[test]\nfn lines() {\n    let lines = fetch();\n    for line in lines {\n        %s\n    }\n}\n",
			`assert!(line.valid());`,
			`assert_ne!(line, "bad");`,
			"assert_ne!(line, \"bad\");\n        assert!(line.valid());",
		},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		surfaces = append(surfaces, surface{
			"absence.test." + ext,
			"import { test, expect } from \"vitest\";\ntest(\"lines\", () => {\n  const lines = fetch();\n  for (const line of lines) {\n    %s\n  }\n});\n",
			`expect(line).toContain("ok");`,
			`expect(line).not.toContain("bad");`,
			"expect(line).not.toContain(\"bad\");\n    expect(line).toContain(\"ok\");",
		})
	}
	for _, s := range surfaces {
		if wait, isWaiting := language.WaitingFor(s.path); isWaiting {
			r := lossScan(t, nil, map[string]string{s.path: fmt.Sprintf(s.tmpl, s.positive)})
			if r.Run.Tests != 0 || hasRule(r, "T621") {
				t.Fatalf("%s: waiting surface unexpectedly analyzed tests=%d", s.path, r.Run.Tests)
			}
			requireUnsupportedSurfaces(t, r.Run.Unsupported, wait.Name)
			continue
		}
		for _, tc := range []struct {
			name, body string
			want       bool
		}{
			{"positive", s.positive, true},
			{"absence only", s.absence, false},
			{"positive and absence", s.mixed, true},
		} {
			r := lossScan(t, nil, map[string]string{s.path: fmt.Sprintf(s.tmpl, tc.body)})
			if r.Run.Tests == 0 {
				t.Fatalf("%s (%s): discovered 0 tests", s.path, tc.name)
			}
			if got := hasRule(r, "T621"); got != tc.want {
				t.Fatalf("%s (%s): T621=%v, want %v", s.path, tc.name, got, tc.want)
			}
		}
	}
}

// A constant arithmetic range such as range(2 ** power) with power bound to a
// literal is nonempty, opaque arithmetic (2 ** get_power()) and unresolved
// counts withhold instead of inventing a zero-iteration path, and a dynamic
// count that can be zero reports T621.
func TestT621ConstantRangeBound(t *testing.T) {
	const tmpl = `def test_range():
    power = %s
    for i in range(2 ** power):
        assert count(i) >= 0
`
	fixed := lossScan(t, nil, map[string]string{"test_range.py": fmt.Sprintf(tmpl, "4")})
	opaqueArith := lossScan(t, nil, map[string]string{"test_range.py": fmt.Sprintf(tmpl, "get_power()")})
	unresolvedCount := lossScan(t, nil, map[string]string{"test_range.py": `def test_range():
    n = get_count()
    for i in range(n):
        assert count(i) >= 0
`})
	zeroOrPositive := lossScan(t, nil, map[string]string{"test_range.py": `def test_range():
    n = 0
    for i in range(n):
        assert count(i) >= 0
`})
	if hasRule(fixed, "T621") {
		t.Fatal("constant range(2 ** 4) should not report T621")
	}
	if hasRule(opaqueArith, "T621") {
		t.Fatal("opaque arithmetic range(2 ** get_power()) should withhold T621")
	}
	if hasRule(unresolvedCount, "T621") {
		t.Fatal("unresolved range(get_count()) should withhold T621")
	}
	if !hasRule(zeroOrPositive, "T621") {
		t.Fatal("possibly-zero range(0 or 2) should report T621")
	}
}

// A sentinel throw inside try whose handler refutes the sentinel message does
// not end in success on the graph path. An empty handler or a check that
// accepts the sentinel still leaves a successful caught-throw path, while a
// separate legitimate failing call still reaches the handler check and
// succeeds.
func TestT624SentinelThrowRefutedInCatch(t *testing.T) {
	const tmpl = `def parse(x):
    return 1

def test_throws():
    try:
        out = parse(None)
        raise Exception("")
    except Exception as e:
        %s
`
	const sentinelLine = 7
	hasSentinelExit := func(p *graph.Path) bool {
		return slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
			return ex != nil && ex.Caught && !ex.Implicit && ex.Span.Line == sentinelLine
		})
	}
	for _, tc := range []struct {
		name, catchBody string
		wantCheck       bool
		wantCaughtPath  bool
	}{
		{"message includes", `assert "expected" in str(e)`, true, false},
		{"message equality", `assert str(e) == "expected"`, true, false},
		{"empty catch", `pass`, false, true},
		{"is not None accepts sentinel", `assert e is not None`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(tmpl, tc.catchBody)
			gt := lowerSingleTest(t, "test_sentinel.py", src)
			if tc.wantCheck && len(gt.Checks) != 1 {
				t.Fatalf("expected 1 handler check, got %d", len(gt.Checks))
			}
			sawSentinel := false
			sawCheckReached := false
			for _, p := range gt.Paths {
				if tc.wantCheck && slices.Contains(p.Checks, gt.Checks[0]) {
					sawCheckReached = true
				}
				if gt.IsPathSuccessful(p) && hasSentinelExit(p) {
					sawSentinel = true
				}
			}
			if tc.wantCheck && !sawCheckReached {
				t.Fatalf("handler check was not reached on any modeled path")
			}
			if sawSentinel != tc.wantCaughtPath {
				t.Fatalf("sentinel caught successful path=%v, want %v", sawSentinel, tc.wantCaughtPath)
			}
		})
	}

	t.Run("legitimate exception path still succeeds while sentinel is refuted", func(t *testing.T) {
		const src = `def parse(x):
    if x is None:
        raise ValueError("expected")
    return 1

def test_throws(arg):
    try:
        out = parse(arg)
        raise Exception("")
    except Exception as e:
        assert "expected" in str(e)
`
		const legitimateSentinelLine = 9
		gt := lowerSingleTest(t, "test_sentinel_ctrl.py", src)
		if len(gt.Checks) != 1 {
			t.Fatalf("expected 1 handler check, got %d", len(gt.Checks))
		}
		sawLegitimateSuccess := false
		sawSentinelSuccess := false
		for _, p := range gt.Paths {
			if !gt.IsPathSuccessful(p) || !p.HasCaughtFailure() || !slices.Contains(p.Checks, gt.Checks[0]) {
				continue
			}
			isSentinel := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
				return ex != nil && ex.Caught && !ex.Implicit && ex.Span.Line == legitimateSentinelLine
			})
			if isSentinel {
				sawSentinelSuccess = true
			} else {
				sawLegitimateSuccess = true
			}
		}
		if !sawLegitimateSuccess || sawSentinelSuccess {
			t.Fatalf("legitimateSuccess=%v sentinelSuccess=%v, want true and false", sawLegitimateSuccess, sawSentinelSuccess)
		}
	})
}

// Narrow exception handlers do not swallow test framework assertion failures,
// so T624 withholds them while still reporting broad handlers.
func TestT624NarrowCatchAcrossSurfaces(t *testing.T) {
	cases := []struct {
		name, path, src string
		want            bool
	}{
		{
			name: "python tuple with AssertionError",
			path: "test_catch.py",
			src:  "def test_t():\n    try:\n        assert False\n    except (ValueError, AssertionError):\n        pass\n",
			want: true,
		},
		{
			name: "python narrow tuple",
			path: "test_catch.py",
			src:  "def test_t():\n    try:\n        assert False\n    except (ValueError, KeyError):\n        pass\n",
			want: false,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, map[string]string{tc.path: tc.src})
		if got := hasRule(r, "T624"); got != tc.want {
			t.Errorf("%s: T624=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTF03ConstantChecksAndT410(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		rule  string
		want  bool
	}{
		{
			name: "python tuple condition T405",
			files: map[string]string{
				"test_t.py": "def test_tuple():\n    assert (price(100, 0.2) == 121.0, 'tax')\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python parenthesized condition with message control",
			files: map[string]string{
				"test_t.py": "def test_paren():\n    assert (price(100, 0.2) == 121.0), 'tax'\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python disjunction with True T405",
			files: map[string]string{
				"test_t.py": "def test_or():\n    assert x == 1 or True\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python disjunction computed control",
			files: map[string]string{
				"test_t.py": "def test_or_ctrl():\n    assert x or y\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python unawaited async call T405",
			files: map[string]string{
				"svc.py":    "async def fetch_total(cart):\n    return 1\n",
				"test_s.py": "from svc import fetch_total\ndef test_unawaited():\n    assert fetch_total(cart)\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python awaited async call control",
			files: map[string]string{
				"svc.py":    "async def fetch_total(cart):\n    return 1\n",
				"test_s.py": "from svc import fetch_total\nasync def test_awaited():\n    assert await fetch_total(cart)\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python method reference not called T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def is_valid(self):\n        return True\n",
				"test_c.py": "from cart import Cart\ndef test_ref():\n    obj = Cart()\n    assert obj.is_valid\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python fresh class instance withholds T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def total(self):\n        return 1\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python class with assigned __len__ lambda withholds T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    __len__ = lambda self: 0\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python class acquiring __bool__ after declaration withholds T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    pass\nCart.__bool__ = lambda self: False\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python subclass withholds T405",
			files: map[string]string{
				"cart.py":   "class Base:\n    def __bool__(self):\n        return False\nclass Cart(Base):\n    pass\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python decorated class withholds T405",
			files: map[string]string{
				"cart.py":   "@decorate\nclass Cart:\n    pass\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python fresh class with __bool__ control",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def __bool__(self):\n        return False\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, tc.rule); got != tc.want {
			t.Errorf("%s: %s=%v, want %v", tc.name, tc.rule, got, tc.want)
		}
	}
}

func TestTF04InertComparisons(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python discarded comparison T408",
			files: map[string]string{
				"shop.py":   "def price(n):\n    return n * 1.2\n",
				"test_i.py": "from shop import price\ndef test_cmp():\n    value = price(100)\n    value == 120.0\n",
			},
			want: true,
		},
		{
			name: "python literal-only comparison control",
			files: map[string]string{
				"test_i.py": "def test_lit():\n    1 == 2\n",
			},
			want: false,
		},
		{
			name: "python comparison inside pytest.raises control",
			files: map[string]string{
				"test_i.py": "import pytest\ndef test_raises():\n    with pytest.raises(TypeError):\n        value < 10\n",
			},
			want: false,
		},
		{
			name: "go dropped reflect.DeepEqual T408",
			files: map[string]string{
				"i.go":      "package p\nfunc calc(n int) int { return n * 2 }\n",
				"i_test.go": "package p\nimport (\n\t\"reflect\"\n\t\"testing\"\n)\nfunc TestEq(t *testing.T) {\n\tgot := calc(2)\n\treflect.DeepEqual(got, 4)\n}\n",
			},
			want: true,
		},
		{
			name: "go comparison decides whether to log",
			files: map[string]string{
				"i.go":      "package p\nfunc calc(n int) int { return n * 2 }\n",
				"i_test.go": "package p\nimport \"testing\"\nfunc TestLog(t *testing.T) {\n\tgot := calc(2)\n\tif got != 4 {\n\t\tt.Logf(\"got %d\", got)\n\t}\n}\n",
			},
			want: false,
		},
		{
			name: "go logging branch with fatal control",
			files: map[string]string{
				"i.go":      "package p\nfunc calc(n int) int { return n * 2 }\n",
				"i_test.go": "package p\nimport \"testing\"\nfunc TestLogFail(t *testing.T) {\n\tgot := calc(2)\n\tif got != 4 {\n\t\tt.Logf(\"got %d\", got)\n\t\tt.Fatal(\"mismatch\")\n\t}\n}\n",
			},
			want: false,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, "T408"); got != tc.want {
			t.Errorf("%s: T408=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTF05IdleChecks(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python assertion after unconditional return T409",
			files: map[string]string{
				"test_idle.py": "def test_ret():\n    x = calc(1)\n    return\n    assert x == 2\n",
			},
			want: true,
		},
		{
			name: "python assertion after conditional return control",
			files: map[string]string{
				"test_idle.py": "def test_cond():\n    x = calc(1)\n    if flag():\n        return\n    assert x == 2\n",
			},
			want: false,
		},
		{
			name: "python uncalled nested function T409",
			files: map[string]string{
				"test_idle.py": "def test_nested():\n    x = calc(1)\n    def verify():\n        assert x == 2\n",
			},
			want: true,
		},
		{
			name: "python called nested function control",
			files: map[string]string{
				"test_idle.py": "def test_nested_called():\n    x = calc(1)\n    def verify():\n        assert x == 2\n    verify()\n",
			},
			want: false,
		},
		{
			name: "go uncalled closure discarded with blank T409",
			files: map[string]string{
				"idle_test.go": "package p\nimport \"testing\"\nfunc TestClosure(t *testing.T) {\n\tcheck := func(t *testing.T) {\n\t\tif calc(1) != 2 {\n\t\t\tt.Fatal(\"bad\")\n\t\t}\n\t}\n\t_ = check\n}\n",
			},
			want: true,
		},
		{
			name: "go closure passed to t.Run control",
			files: map[string]string{
				"idle_test.go": "package p\nimport \"testing\"\nfunc TestSub(t *testing.T) {\n\tcheck := func(t *testing.T) {\n\t\tif calc(1) != 2 {\n\t\t\tt.Fatal(\"bad\")\n\t\t}\n\t}\n\tt.Run(\"sub\", check)\n}\n",
			},
			want: false,
		},
		{
			name: "python check after raising call in pytest.raises(ValueError) T409",
			files: map[string]string{
				"prod.py":      "items = []\ndef add_item(n):\n    if n < 0:\n        raise ValueError('neg')\n    items.append(n)\n",
				"test_idle.py": "import pytest\nfrom prod import add_item, items\ndef test_raises():\n    with pytest.raises(ValueError):\n        add_item(-1)\n        assert items == []\n",
			},
			want: true,
		},
		{
			name: "python check in pytest.raises(AssertionError) control",
			files: map[string]string{
				"prod.py":      "items = []\ndef add_item(n):\n    if n < 0:\n        raise ValueError('neg')\n    items.append(n)\n",
				"test_idle.py": "import pytest\nfrom prod import add_item, items\ndef test_raises_assert():\n    with pytest.raises(AssertionError):\n        add_item(-1)\n        assert items == []\n",
			},
			want: false,
		},
		{
			name: "python check in pytest.warns control",
			files: map[string]string{
				"test_idle.py": "import pytest\ndef test_warns():\n    with pytest.warns(RuntimeWarning):\n        x = calc(1)\n        assert x == 2\n",
			},
			want: false,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, "T409"); got != tc.want {
			t.Errorf("%s: T409=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEmptyLoopWithCallback(t *testing.T) {
	for _, s := range []struct {
		file, test, prod, runner, check, noop, unused, early string
	}{
		{"test_items.py", `from prod import fetch, each
def test_items():
    for x in fetch():
        assert x == 3
    def on_item(item):
        %s
    %seach(on_item)
`, "prod.py", "import sys\ndef fetch(): return sys.argv[1:]\ndef each(cb): %s\n", "assert item > 1", "return item", "pass", "if fetch(): return\n    "},
		{"items_test.go", `package p
import "testing"
func TestItems(t *testing.T) {
    for _, row := range fetch() {
        if row != "a" { t.Fatal() }
    }
    check := func(i int) { %s }
    %seach(check)
}
`, "prod.go", "package p\nimport \"os\"\nfunc fetch() []string { return os.Args[1:] }\nfunc each(cb func(int)){%s}", "if i<2 { t.Error(i) }", "_ = i", "", "if testing.Short() { return }; "},
	} {
		for _, tc := range []struct {
			name, run, body string
			empty           bool
		}{
			{"checks supplied input", "cb(1)", s.check, false},
			{"does not check", "cb(1)", s.noop, true},
			{"does not invoke", s.unused, s.check, true},
		} {
			t.Run(s.file+"/"+tc.name, func(t *testing.T) {
				files := map[string]string{s.prod: fmt.Sprintf(s.runner, tc.run), s.file: fmt.Sprintf(s.test, tc.body, "")}
				r := lossScan(t, nil, files)
				requireSingleTest(t, tc.name, r, true)
				if got := hasRule(r, "T621"); got != tc.empty {
					t.Fatalf("T621=%v, want %v", got, tc.empty)
				}
			})
		}
		t.Run(s.file+"/separate return", func(t *testing.T) {
			g := lowerForExits(t, s.file, map[string]string{s.prod: fmt.Sprintf(s.runner, "cb(1)"), s.file: fmt.Sprintf(s.test, s.check, s.early)})
			var bypass, open bool
			for _, p := range g.Paths {
				if len(p.Checks) != 0 {
					continue
				}
				empty, known := g.ChecksNothingOn(p)
				if slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "each" }) {
					open = open || !known
				} else {
					bypass = bypass || known && empty
				}
			}
			if !open || !bypass {
				t.Fatalf("open callback path=%v, unchecked return=%v", open, bypass)
			}
		})
	}
}

func TestDeclaredCallbackReceivesInput(t *testing.T) {
	const source = `from prod import fetch, each

def check(item):
    assert item != 0

def test_items():
    for x in fetch():
        assert x == 3
    alias = check
    each(alias)
`
	for _, tc := range []struct {
		body  string
		empty bool
	}{
		{"cb(0)", false},
		{"pass", true},
	} {
		r := lossScan(t, nil, map[string]string{
			"prod.py":       "import sys\ndef fetch(): return sys.argv[1:]\ndef each(cb): " + tc.body + "\n",
			"test_items.py": source,
		})
		requireSingleTest(t, tc.body, r, true)
		if got := hasRule(r, "T621"); got != tc.empty {
			t.Errorf("%s: T621=%v, want %v", tc.body, got, tc.empty)
		}
	}
}
