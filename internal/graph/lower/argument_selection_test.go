package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func parsePythonCallable(t *testing.T, source string) syntax.Node {
	t.Helper()
	surface, _ := language.ForPath("sample.py")
	tree, err := syntax.Parse("sample.py", surface, []byte(source))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %q: err=%v losses=%d", source, err, len(tree.Losses()))
	}
	var found syntax.Node
	for _, n := range tree.Preorder() {
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			found = n
			break
		}
	}
	if !found.Valid() {
		t.Fatalf("no callable found in %q", source)
	}
	return found
}

func lowerPythonTest(t *testing.T, source string) *graph.Test {
	t.Helper()
	surface, _ := language.ForPath("test_args.py")
	tree, err := syntax.Parse("test_args.py", surface, []byte(source))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %q: err=%v losses=%d", source, err, len(tree.Losses()))
	}
	set := frameworks.Builtin()
	p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	tests, open, err := New(p, set, lifecycle.New(p, set, nil)).File(tree, graph.FileLimit)
	if err != nil || len(open) != 0 || len(tests) != 1 {
		t.Fatalf("lower: tests=%d open=%d err=%v", len(tests), len(open), err)
	}
	return tests[0]
}

func TestPythonArgumentProjection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		source    string
		param     int
		given     []passed
		wantArg   int
		wantKnown bool
	}{
		{"def positional-only ignores same-named kwarg", "def f(x, /, **kw):\n    return x\n", 1, []passed{{}, {label: "x"}}, 0, true},
		{"lambda positional-only ignores same-named kwarg", "f = lambda x, /, **kw: x\n", 1, []passed{{}, {label: "x"}}, 0, true},
		{"def positional-only control with distinct kwarg", "def f(x, /, **kw):\n    return x\n", 1, []passed{{}, {label: "y"}}, 0, true},
		{"def positional-only rejects labeled-only call", "def f(x, /, **kw):\n    return x\n", 1, []passed{{label: "x"}}, -1, true},
		{"def variadic kwargs target is unknown", "def f(x, /, **kw):\n    return kw\n", 2, []passed{{}, {label: "x"}}, 0, false},
		{"def keyword-only rejects positional arg", "def f(*, x=1):\n    return x\n", 1, []passed{{}}, -1, true},
		{"lambda keyword-only rejects positional arg", "f = lambda *, x=1: x\n", 1, []passed{{}}, -1, true},
		{"def keyword-only accepts labeled arg", "def f(*, x=1):\n    return x\n", 1, []passed{{label: "x"}}, 0, true},
		{"lambda keyword-only accepts labeled arg", "f = lambda *, x=1: x\n", 1, []passed{{label: "x"}}, 0, true},
		{"def keyword-only after varargs selects labeled arg", "def g(*args, d=1, **kw):\n    return d\n", 2, []passed{{}, {}, {label: "d"}, {label: "e"}}, 2, true},
		{"lambda keyword-only after varargs selects labeled arg", "g = lambda *args, d=1, **kw: d\n", 2, []passed{{}, {}, {label: "d"}, {label: "e"}}, 2, true},
		{"def keyword-only after varargs omitted", "def g(*args, d=1, **kw):\n    return d\n", 2, []passed{{}, {}}, -1, true},
		{"def varargs target itself is unknown", "def g(*args, d=1, **kw):\n    return args\n", 1, []passed{{}, {}}, 0, false},
		{"unknown list spread returns unknown", "def f(x, /, **kw):\n    return x\n", 1, []passed{{spread: true}, {label: "x"}}, 0, false},
		{"unknown map spread returns unknown", "def f(x, /, **kw):\n    return x\n", 1, []passed{{}, {spread: true, keyed: true}}, 0, false},
		{"ordinary parameter selects labeled arg", "def f(x, y=1):\n    return x\n", 1, []passed{{label: "x"}}, 0, true},
		{"ordinary omitted parameter reports absent", "def f(x, y=1):\n    return y\n", 2, []passed{{label: "x"}}, -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fn := parsePythonCallable(t, tc.source)
			gotArg, gotKnown := taken(fn, tc.param, tc.given, false)
			if gotArg != tc.wantArg || gotKnown != tc.wantKnown {
				t.Errorf("taken(param=%d) = (%d, %t), want (%d, %t)", tc.param, gotArg, gotKnown, tc.wantArg, tc.wantKnown)
			}
		})
	}
}

func TestPythonArgumentBindingAndDependencies(t *testing.T) {
	t.Parallel()

	t.Run("positional-only binds positional and preserves same-named kwarg in kwargs", func(t *testing.T) {
		for name, src := range map[string]string{
			"def value": `def test_case():
    def f(x, /, **kw):
        return x
    assert f(1, x=2) == 1
`,
			"lambda value": `def test_case():
    f = lambda x, /, **kw: x
    assert f(1, x=2) == 1
`,
			"def control distinct kwarg": `def test_case():
    def f(x, /, **kw):
        return x
    assert f(1, y=2) == 1
`,
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				if got := test.Checks[0].Operands[0].Raw; got != "1" {
					t.Errorf("bound x = %q, want \"1\"", got)
				}
			})
		}

		for name, tc := range map[string]struct{ key, src string }{
			"def kwargs deps same name": {"x", `def test_case():
    def f(x, /, **kw):
        return kw
    r = f(1, x=2)
    assert r
`},
			"lambda kwargs deps same name": {"x", `def test_case():
    f = lambda x, /, **kw: kw
    r = f(1, x=2)
    assert r
`},
			"def kwargs deps control": {"y", `def test_case():
    def f(x, /, **kw):
        return kw
    r = f(1, y=2)
    assert r
`},
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, tc.src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 1 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				kw := test.Checks[0].Operands[0]
				if len(kw.Deps) != 1 {
					t.Fatalf("kwargs deps = %v, want one pair", depRaws(kw))
				}
				checkKeywordPair(t, kw, tc.key, "2")
			})
		}
	})

	t.Run("keyword-only binds default when omitted or behind varargs and accepts labeled arg", func(t *testing.T) {
		for name, tc := range map[string]struct {
			src  string
			want string
		}{
			"def varargs absorbs positional and keyword-only uses default": {
				src:  "def test_case():\n    def f(*args, x=1):\n        return x\n    assert f(2) == 1\n",
				want: "1",
			},
			"lambda varargs absorbs positional and keyword-only uses default": {
				src:  "def test_case():\n    f = lambda *args, x=1: x\n    assert f(2) == 1\n",
				want: "1",
			},
			"def omitted keyword-only uses default": {
				src:  "def test_case():\n    def f(*, x=1):\n        return x\n    assert f() == 1\n",
				want: "1",
			},
			"lambda omitted keyword-only uses default": {
				src:  "def test_case():\n    f = lambda *, x=1: x\n    assert f() == 1\n",
				want: "1",
			},
			"def accepts labeled": {
				src:  "def test_case():\n    def f(*, x=1):\n        return x\n    assert f(x=2) == 2\n",
				want: "2",
			},
			"lambda accepts labeled": {
				src:  "def test_case():\n    f = lambda *, x=1: x\n    assert f(x=2) == 2\n",
				want: "2",
			},
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, tc.src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				if got := test.Checks[0].Operands[0].Raw; got != tc.want {
					t.Errorf("bound x = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("variadics separate positional and keyed arguments and spreads by identity", func(t *testing.T) {
		for name, defs := range map[string]string{
			"def":    "    def get_args(*args, d=1, **kw): return args\n    def get_d(*args, d=1, **kw): return d\n    def get_kw(*args, d=1, **kw): return kw\n",
			"lambda": "    get_args = lambda *args, d=1, **kw: args\n    get_d = lambda *args, d=1, **kw: d\n    get_kw = lambda *args, d=1, **kw: kw\n",
		} {
			t.Run(name, func(t *testing.T) {
				src := "def test_case():\n    xs = [11]\n    extra = {'k': 22}\n" + defs +
					"    a = get_args(10, *xs, d=30, z=40, **extra)\n" +
					"    b = get_d(10, *xs, d=30, z=40, **extra)\n" +
					"    c = get_kw(10, *xs, d=30, z=40, **extra)\n" +
					"    assert a\n    assert b == 30\n    assert c\n    assert xs\n    assert extra\n"
				test := lowerPythonTest(t, src)
				if len(test.Checks) != 5 {
					t.Fatalf("got %d checks, want 5", len(test.Checks))
				}
				argsVal, dVal, kwVal := test.Checks[0].Operands[0], test.Checks[1].Operands[0], test.Checks[2].Operands[0]
				xsVal, extraVal := test.Checks[3].Operands[0], test.Checks[4].Operands[0]
				if len(argsVal.Deps) != 2 || argsVal.Deps[0].Raw != "10" || len(argsVal.Deps[1].Deps) != 1 || argsVal.Deps[1].Deps[0] != xsVal {
					t.Errorf("*args deps = %v, want [10, spread(xs)]", depRaws(argsVal))
				}
				if dVal.Raw != "30" || dVal.Unknown {
					t.Errorf("d = %q (unknown=%v), want \"30\" known", dVal.Raw, dVal.Unknown)
				}
				if len(kwVal.Deps) != 2 || kwVal.Deps[1].Kind != spreadKind || len(kwVal.Deps[1].Deps) != 1 || kwVal.Deps[1].Deps[0] != extraVal {
					t.Fatalf("**kw deps = %v, want [z=40, spread(extra)]", depRaws(kwVal))
				}
				checkKeywordPair(t, kwVal, "z", "40")
			})
		}
	})

	t.Run("unknown spreads block only compatible defaults", func(t *testing.T) {
		for name, tc := range map[string]struct {
			src         string
			wantUnknown bool
			wantRaw     string
		}{
			"ordinary default blocked by list spread": {
				src:         "def test_case(xs):\n    def f(a=1, b=2):\n        return b\n    assert f(10, *xs) == 2\n",
				wantUnknown: true,
			},
			"positional-only default blocked by list spread": {
				src:         "def test_case(xs):\n    def f(x=1, /, **kw):\n        return x\n    assert f(*xs) == 1\n",
				wantUnknown: true,
			},
			"positional-only default preserved across map spread": {
				src:         "def test_case(extra):\n    def f(x=1, /, **kw):\n        return x\n    assert f(**extra) == 1\n",
				wantUnknown: false,
				wantRaw:     "1",
			},
			"keyword-only default blocked by map spread": {
				src:         "def test_case(extra):\n    def f(*, x=1):\n        return x\n    assert f(**extra) == 1\n",
				wantUnknown: true,
			},
			"keyword-only default preserved across list spread with varargs": {
				src:         "def test_case(xs):\n    def f(*args, x=1):\n        return x\n    assert f(*xs) == 1\n",
				wantUnknown: false,
				wantRaw:     "1",
			},
			"keyword-only with bare list spread is unknown": {
				src:         "def test_case(xs):\n    def f(*, x=1):\n        return x\n    assert f(*xs) == 1\n",
				wantUnknown: true,
			},
			"positional-only with bare map spread is unknown": {
				src:         "def test_case(extra):\n    def f(x=1, /):\n        return x\n    assert f(**extra) == 1\n",
				wantUnknown: true,
			},
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, tc.src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				v := test.Checks[0].Operands[0]
				if tc.wantUnknown {
					if !v.Unknown {
						t.Errorf("expected Unknown=true under spread, got Unknown=false raw=%q", v.Raw)
					}
					return
				}
				if v.Unknown || v.Raw != tc.wantRaw {
					t.Errorf("bound value = (%q, unknown=%v), want (%q, unknown=false)", v.Raw, v.Unknown, tc.wantRaw)
				}
			})
		}
	})
	t.Run("strict python binding rejects invalid calls and preserves valid controls", func(t *testing.T) {
		for name, tc := range map[string]struct {
			src         string
			wantUnknown bool
			wantKind    string
		}{
			"def kwonly surplus positional":        {src: "def test_case():\n    def f(*, x=1): return x\n    assert f(2) == 1\n", wantUnknown: true},
			"lambda kwonly surplus positional":     {src: "def test_case():\n    f = lambda *, x=1: x\n    assert f(2) == 1\n", wantUnknown: true},
			"def kwonly surplus plus keyword":      {src: "def test_case():\n    def f(*, x=1): return x\n    assert f(2, x=3) == 3\n", wantUnknown: true},
			"def ordinary surplus positional":      {src: "def test_case():\n    def f(a=1): return a\n    assert f(1, 2) == 1\n", wantUnknown: true},
			"def unexpected keyword":               {src: "def test_case():\n    def f(a=1): return a\n    assert f(bogus=2) == 1\n", wantUnknown: true},
			"def positional-only as keyword":       {src: "def test_case():\n    def f(a=1, /): return a\n    assert f(a=2) == 1\n", wantUnknown: true},
			"def duplicate pos and keyword":        {src: "def test_case():\n    def f(x, y=2): return x\n    assert f(1, x=2) == 2\n", wantUnknown: true},
			"lambda duplicate pos and keyword":     {src: "def test_case():\n    f = lambda x, y=2: x\n    assert f(1, x=2) == 2\n", wantUnknown: true},
			"def missing required parameter":       {src: "def test_case():\n    def f(x): return x\n    assert f() == 1\n", wantUnknown: true},
			"bound receiver valid default":         {src: "class TestC:\n    def m(self, *, x=1): return x\n    def test_case(self):\n        assert self.m() == 1\n", wantKind: "number"},
			"bound receiver valid keyword":         {src: "class TestC:\n    def m(self, *, x=1): return x\n    def test_case(self):\n        assert self.m(x=\"two\") == \"two\"\n", wantKind: "text"},
			"bound receiver surplus positional":    {src: "class TestC:\n    def m(self, *, x=1): return x\n    def test_case(self):\n        assert self.m(2) == 1\n", wantUnknown: true},
			"bound receiver duplicate self":        {src: "class TestC:\n    def m(self, *, x=1): return x\n    def test_case(self):\n        assert self.m(self=self) == 1\n", wantUnknown: true},
			"bound receiver duplicate self kwargs": {src: "class TestC:\n    def m(self, **kw): return \"ok\"\n    def test_case(self):\n        assert self.m(self=self) == \"ok\"\n", wantUnknown: true},
			"bound receiver posonly self kwargs":   {src: "class TestC:\n    def m(self, /, **kw): return \"ok\"\n    def test_case(self):\n        assert self.m(self=self) == \"ok\"\n", wantKind: "text"},
			"bound receiver valid kwargs control":  {src: "class TestC:\n    def m(self, **kw): return \"ok\"\n    def test_case(self):\n        assert self.m(other=1) == \"ok\"\n", wantKind: "text"},
			"surplus positional with map spread":   {src: "def test_case(kw):\n    def f(a=\"ok\", **rest): return a\n    assert f(\"ok\", 2, **kw) == \"ok\"\n", wantUnknown: true},
			"valid positional with map spread":     {src: "def test_case(kw):\n    def f(a, **rest): return a\n    assert f(\"ok\", **kw) == \"ok\"\n", wantKind: "text"},
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, tc.src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				v := test.Checks[0].Operands[0]
				if v.Origin != nil && v.Origin.Returned != nil {
					v = v.Origin.Returned
				}
				if tc.wantUnknown {
					isUnknown := v.Unknown || (v.Kind == "call" && (v.Origin == nil || v.Origin.Returned == nil))
					if !isUnknown || v.Kind == "number" || v.Kind == "text" {
						t.Errorf("expected unknown result on invalid call, got unknown=%v kind=%q raw=%q",
							v.Unknown, v.Kind, v.Raw)
					}
					return
				}
				if v.Unknown || v.Kind != tc.wantKind {
					t.Errorf("bound value unknown=%v kind=%q, want %q", v.Unknown, v.Kind, tc.wantKind)
				}
			})
		}
	})
}

func TestJSTSPermissiveSurplusArguments(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	for _, path := range []string{"surplus.test.js", "surplus.test.ts"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			src := "test('surplus', () => {\n  function f(a = 1) { return a }\n  expect(f(1, 2)).toBe(1)\n})\n"
			surface, _ := language.ForPath(path)
			tree, err := syntax.Parse(path, surface, []byte(src))
			if err != nil || len(tree.Losses()) != 0 {
				t.Fatalf("parse %s: err=%v losses=%d", path, err, len(tree.Losses()))
			}
			p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
			tests, open, err := New(p, set, nil).File(tree, graph.FileLimit)
			if err != nil || len(open) != 0 || len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("lower %s: tests=%d open=%d err=%v", path, len(tests), len(open), err)
			}
			if got := tests[0].Checks[0].Operands[0].Raw; got != "1" {
				t.Errorf("%s permissive surplus call returned %q, want \"1\"", path, got)
			}
		})
	}
}

func checkKeywordPair(t *testing.T, kw *graph.Value, key, value string) {
	t.Helper()
	pair := kw.Deps[0]
	if kw.Kind != collectionKind || kw.Name != "map" || !slices.Equal(kw.Args, kw.Deps) ||
		pair.Kind != pairKind || pair.Name != key || len(pair.Deps) != 2 || !slices.Equal(pair.Args, pair.Deps) {
		t.Fatalf("expected map entry %s=%s, got %+v", key, value, pair)
	}
	k, v := pair.Deps[0], pair.Deps[1]
	if text, ok := k.DecodedText(); !ok || text != key || v.Raw != value || v.Unknown ||
		pair.Raw != key+"="+value || pair.Span != k.Span || k.Line != v.Line || k.Start >= v.Start || k.End != v.End {
		t.Errorf("expected %s=%s at the supplied argument, got key %+v value %+v", key, value, k, v)
	}
}

func depRaws(v *graph.Value) []string {
	out := make([]string, 0, len(v.Deps))
	for _, d := range v.Deps {
		out = append(out, d.Raw)
	}
	slices.Sort(out)
	return out
}
