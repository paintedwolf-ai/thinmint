package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
	tests, open, err := New(p, set, nil).File(tree, graph.FileLimit)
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

		for name, src := range map[string]string{
			"def kwargs deps same name": `def test_case():
    def f(x, /, **kw):
        return kw
    r = f(1, x=2)
    assert r
`,
			"lambda kwargs deps same name": `def test_case():
    f = lambda x, /, **kw: kw
    r = f(1, x=2)
    assert r
`,
			"def kwargs deps control": `def test_case():
    def f(x, /, **kw):
        return kw
    r = f(1, y=2)
    assert r
`,
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 1 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				kw := test.Checks[0].Operands[0]
				if len(kw.Deps) != 1 || kw.Deps[0].Raw != "2" {
					t.Errorf("kwargs deps = %v, want single dep with raw \"2\"", depRaws(kw))
				}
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

	t.Run("variadics separate positional and keyed arguments and spreads", func(t *testing.T) {
		src := `def test_case(xs, extra):
    def get_args(*args, d=1, **kw):
        return args
    def get_d(*args, d=1, **kw):
        return d
    def get_kw(*args, d=1, **kw):
        return kw
    a = get_args(10, *xs, d=30, **extra)
    b = get_d(10, *xs, d=30, **extra)
    c = get_kw(10, *xs, d=30, **extra)
    assert a
    assert b == 30
    assert c
`
		test := lowerPythonTest(t, src)
		if len(test.Checks) != 3 {
			t.Fatalf("got %d checks, want 3", len(test.Checks))
		}
		argsVal := test.Checks[0].Operands[0]
		if len(argsVal.Deps) != 2 {
			t.Errorf("*args deps = %v (len %d), want 2 (positional 10 + *xs)", depRaws(argsVal), len(argsVal.Deps))
		}
		if got := test.Checks[1].Operands[0].Raw; got != "30" {
			t.Errorf("d = %q, want \"30\"", got)
		}
		kwVal := test.Checks[2].Operands[0]
		if len(kwVal.Deps) != 1 {
			t.Errorf("**kw deps = %v (len %d), want 1 (**extra only)", depRaws(kwVal), len(kwVal.Deps))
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
			"keyword-only default preserved across list spread": {
				src:         "def test_case(xs):\n    def f(*, x=1):\n        return x\n    assert f(*xs) == 1\n",
				wantUnknown: false,
				wantRaw:     "1",
			},
		} {
			t.Run(name, func(t *testing.T) {
				test := lowerPythonTest(t, tc.src)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatalf("unexpected checks: %+v", test.Checks)
				}
				v := test.Checks[0].Operands[0]
				if tc.wantUnknown {
					if v.Raw == "1" || v.Raw == "2" {
						t.Errorf("expected unknown value under spread, got concrete raw=%q", v.Raw)
					}
					return
				}
				if v.Raw != tc.wantRaw {
					t.Errorf("bound value raw = %q, want %q", v.Raw, tc.wantRaw)
				}
			})
		}
	})
}

func depRaws(v *graph.Value) []string {
	out := make([]string, 0, len(v.Deps))
	for _, d := range v.Deps {
		out = append(out, d.Raw)
	}
	slices.Sort(out)
	return out
}
