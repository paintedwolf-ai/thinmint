package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func scanPythonSpreadReport(t *testing.T, plan *query.Plan, source string) *Report {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test_spread_binding.py")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_spread_binding.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	t.Chdir(dir)
	report, err := Scan(plan, Options{
		Frameworks: frameworks.Builtin(),
		Severity:   "low",
		Workers:    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Run.Tests != 1 {
		t.Fatalf("tests=%d, want 1", report.Run.Tests)
	}
	if len(report.Run.Errors) != 0 {
		t.Fatalf("unexpected scan errors: %+v", report.Run.Errors)
	}
	return report
}

func TestForwardedKeywordLookup(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	for _, tc := range []struct {
		formals, lookup, actuals string
		text                     bool
	}{
		{"value", "value", "value='green'", true},
		{"*values", "values[0]", "'green'", true},
		{"**kw", "kw['color']", "color='green', extra=1", true},
		{"**kw", "kw['color']", "extra=1, color='green'", true},
		{"extra, **kw", "kw['color']", "extra=1, color='green'", true},
		{"extra, **kw", "kw['extra']", "extra='green', color=1", false},
		{"**kw", "kw[0]", "color='green'", false},
	} {
		for _, prefix := range []string{"", "gr"} {
			source := `def check(value):
    assert value.startswith("` + prefix + `")
def forward(fn, ` + tc.formals + `):
    fn(` + tc.lookup + `)
def test_case():
    forward(check, ` + tc.actuals + `)
`
			report := scanPythonSpreadReport(t, plan, source)
			var sites []int
			for _, group := range report.Groups {
				for _, f := range group.Findings {
					if f.Rule.ID == "T405" {
						sites = append(sites, f.Span.Line)
					}
				}
			}
			var want []int
			if tc.text && prefix == "" {
				want = []int{2}
			}
			if !slices.Equal(sites, want) || tc.text && report.Run.Unknowns.Extents["call"] != 0 {
				t.Errorf("%sT405 lines %v, unknowns %+v", source, sites, report.Run.Unknowns)
			}
		}
	}
}

func TestPythonMappingSpreadStrictBinding(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	cases := []struct {
		name     string
		source   string
		wantRule bool
	}{
		{
			name: "duplicate positional and literal mapping spread with kwargs",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f("ok", **{"a": "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "duplicate positional and literal mapping spread without kwargs",
			source: `def test_case():
    def f(a="ok"):
        return "ok"
    s = f("ok", **{"a": "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "duplicate positional and escaped key in literal mapping spread",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f("ok", **{"\x61": "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "unexpected literal mapping spread key without kwargs",
			source: `def test_case():
    def f(a="ok"):
        return "ok"
    s = f("ok", **{"b": "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "duplicate key across two mapping spreads",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f(**{"a": "1"}, **{"a": "2"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "duplicate explicit keyword and mapping spread",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f(a="1", **{"a": "2"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "single mapping literal collapses duplicate keys",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f(**{"a": "1", "a": "2"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "distinct literal mapping spread key with kwargs",
			source: `def test_case():
    def f(a="ok", **kw):
        return "ok"
    s = f("ok", **{"b": "x"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "opaque mapping spread with kwargs remains valid control",
			source: `def test_case(d):
    def f(a="ok", **kw):
        return "ok"
    s = f("ok", **d)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "positional-only parameter allows same key in kwargs spread",
			source: `def test_case():
    def f(a="ok", /, **kw):
        return "ok"
    s = f("ok", **{"a": "x"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "positional-only parameter rejects same key without kwargs",
			source: `def test_case():
    def f(a="ok", /):
        return "ok"
    s = f("ok", **{"a": "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "bound receiver rejects duplicate self in mapping spread",
			source: `class TestC:
    def m(self, **kw):
        return "ok"

    def test_case(self):
        assert "" in self.m(**{"self": self})
`,
			wantRule: false,
		},
		{
			name: "positional-only receiver allows self key in kwargs spread",
			source: `class TestC:
    def m(self, /, **kw):
        return "ok"

    def test_case(self):
        assert "" in self.m(**{"self": self})
`,
			wantRule: true,
		},
		{
			name: "known empty mapping spread cannot satisfy required parameter",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(**{})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "opaque mapping spread may satisfy required parameter",
			source: `def test_case(d):
    def f(a):
        return "ok"
    s = f(**d)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "known empty mapping spread preserves compatible default",
			source: `def test_case():
    def f(a="ok"):
        return a
    s = f(**{})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "disjoint literal mapping spread preserves compatible default",
			source: `def test_case():
    def f(a="ok", **kw):
        return a
    s = f(**{"b": "x"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "overriding literal mapping spread does not assume default value",
			source: `def test_case(val):
    def f(a="ok", **kw):
        return a
    s = f(**{"a": val})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "opaque mapping spread does not assume default value",
			source: `def test_case(d):
    def f(a="ok", **kw):
        return a
    s = f(**d)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "nested empty mapping spread preserves valid binding",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(**{"a": 1, **{}})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "nested mapping spread overrides same key within single dict",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(**{"a": 1, **{"a": 2}})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "nested mapping spread with extra key rejects without kwargs",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(**{"a": 1, **{"b": 2}})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "nested unknown mapping spread without kwargs stays conservatively rejected",
			source: `def test_case(d):
    def f(a):
        return "ok"
    s = f(**{"a": 1, **d})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "nested unknown mapping spread with kwargs remains valid",
			source: `def test_case(d):
    def f(a, **kw):
        return "ok"
    s = f(**{"a": 1, **d})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "literal numeric key rejected for fixed parameter",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(**{1: "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "literal numeric key rejected even with kwargs",
			source: `def test_case():
    def f(**kw):
        return "ok"
    s = f(**{1: "x"})
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "dynamic key admitted with kwargs",
			source: `def test_case(k):
    def f(**kw):
        return "ok"
    s = f(**{k: "x"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "valid string key admitted with kwargs",
			source: `def test_case():
    def f(**kw):
        return "ok"
    s = f(**{"a": "x"})
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "trailing positional after spread reaches helper check on second parameter",
			source: `def test_case():
    def check_second(a, b):
        assert b.startswith("")
    check_second(*["x"], "ok")
`,
			wantRule: true,
		},
		{
			name: "trailing positional after spread binds second parameter return value",
			source: `def test_case():
    def return_second(a, b):
        return b
    s = return_second(*[123], "ok")
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "trailing positional after spread does not misbind first parameter",
			source: `def test_case():
    def return_first(a, b):
        return a
    s = return_first(*[123], "ok")
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "positional between empty leading spread and trailing spread binds first parameter",
			source: `def test_case():
    def return_first(a, b):
        return a
    s = return_first(*[], "ok", *[123])
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "positional between empty leading spread and trailing spread does not misbind second parameter",
			source: `def test_case():
    def return_second(a, b):
        return b
    s = return_second(*[], "ok", *[123])
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "positional between non-empty leading spread and empty trailing spread binds second parameter",
			source: `def test_case():
    def return_second(a, b):
        return b
    s = return_second(*[123], "ok", *[])
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "positional between non-empty leading spread and empty trailing spread does not misbind first parameter",
			source: `def test_case():
    def return_first(a, b):
        return a
    s = return_first(*[123], "ok", *[])
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "empty leading spread before sole positional argument remains valid",
			source: `def test_case():
    def f(a):
        return a
    s = f(*[], "ok")
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "empty list spread alone cannot satisfy required parameter",
			source: `def test_case():
    def f(a):
        return "ok"
    s = f(*[])
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "positional between two unknown spreads does not claim definite first slot",
			source: `def test_case(xs, ys):
    def return_first(a, b):
        return a
    s = return_first(*xs, "ok", *ys)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "positional between two unknown spreads does not claim definite second slot",
			source: `def test_case(xs, ys):
    def return_second(a, b):
        return b
    s = return_second(*xs, "ok", *ys)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "single-item exact list spread rejects missing second required parameter",
			source: `def test_case():
    def f(a, b):
        return "ok"
    s = f(*[123])
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "two-item exact list spread satisfies two required parameters",
			source: `def test_case():
    def f(a, b):
        return "ok"
    s = f(*[1, 2])
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "single-item exact list spread preserves optional second default",
			source: `def test_case():
    def f(a, b="ok"):
        return b
    s = f(*[1])
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "unknown-length list spread remains admissible for two required parameters",
			source: `def test_case(xs):
    def f(a, b):
        return "ok"
    s = f(*xs)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "empty leading spread with varargs binds required parameter directly",
			source: `def test_case():
    def f(a, *args):
        return a
    s = f(*[], "ok")
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "empty spread alone with varargs rejects missing required parameter",
			source: `def test_case():
    def f(a, *args):
        return "ok"
    s = f(*[])
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "non-empty list spread with varargs rejects collision with keyword-bound fixed parameter",
			source: `def test_case():
    def f(a, *args):
        return "ok"
    s = f(*[1], a=2)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "empty list spread with varargs allows keyword-bound fixed parameter",
			source: `def test_case():
    def f(a, *args):
        return "ok"
    s = f(*[], a=2)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "multi-item list spread with varargs spills surplus into star args",
			source: `def test_case():
    def f(a, *args):
        return "ok"
    s = f(*[1, 2])
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "unknown list spread with varargs and keyword-bound fixed parameter remains conservatively admissible",
			source: `def test_case(xs):
    def f(a, *args):
        return "ok"
    s = f(*xs, a=2)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "unknown list spread before first-parameter keyword cannot supply later required parameter",
			source: `def test_case(xs):
    def f(a, b):
        return "ok"
    s = f(*xs, a=2)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "unknown list spread before second-parameter keyword can supply first required parameter",
			source: `def test_case(xs):
    def f(a, b):
        return "ok"
    s = f(*xs, b=2)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "nested unknown list spread before first-parameter keyword rejects impossible call",
			source: `def test_case(xs):
    def f(a, b):
        return "ok"
    s = f(*[*xs], a=2)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "nested unknown list spread before second-parameter keyword enters helper",
			source: `def test_case(xs):
    def f(a, b):
        return "ok"
    s = f(*[*xs], b=2)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "unknown list spread with map spread still rejects when no positional slot is reachable",
			source: `def test_case(xs, kw):
    def f(a, b):
        return "ok"
    s = f(*xs, a=2, **kw)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "empty list spread with map spread allows keyword-bound first parameter",
			source: `def test_case(kw):
    def f(a, b):
        return "ok"
    s = f(*[], a=2, **kw)
    assert s.startswith("")
`,
			wantRule: true,
		},
		{
			name: "unknown list spread before keyword-bound first parameter rejects even when second has default",
			source: `def test_case(xs):
    def f(a, b="ok"):
        return b
    s = f(*xs, a=2)
    assert s.startswith("")
`,
			wantRule: false,
		},
		{
			name: "empty list spread before keyword-bound first parameter preserves second default",
			source: `def test_case():
    def f(a, b="ok"):
        return b
    s = f(*[], a=2)
    assert s.startswith("")
`,
			wantRule: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := scanPythonSpreadReport(t, plan, tc.source)
			var t405Sites []int
			for _, g := range report.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" {
						if f.Span.Path != "test_spread_binding.py" {
							t.Errorf("unexpected T405 path: %+v", f.Span)
						}
						t405Sites = append(t405Sites, f.Span.Line)
					}
				}
			}
			hasT405 := len(t405Sites) > 0
			if hasT405 != tc.wantRule {
				t.Fatalf("t405Sites=%v (hasT405=%t), want hasT405=%t; unknowns=%+v", t405Sites, hasT405, tc.wantRule, report.Run.Unknowns)
			}
			if tc.wantRule && report.Run.Unknowns.Extents["call"] != 0 {
				t.Fatalf("expected 0 call unknowns for valid binding, got %+v", report.Run.Unknowns)
			}
		})
	}

	t.Run("helper-derived finding location distinguishes valid reverse keyword from impossible spread", func(t *testing.T) {
		validSrc := `def test_case(xs):
    def helper(a, b):
        assert "ok".startswith("")
    helper(*xs, b=2)
`
		validReport := scanPythonSpreadReport(t, plan, validSrc)
		var validLines []int
		for _, g := range validReport.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" && f.Span.Path == "test_spread_binding.py" {
					validLines = append(validLines, f.Span.Line)
				}
			}
		}
		if len(validLines) != 1 || validLines[0] != 3 {
			t.Fatalf("valid helper T405 lines = %v, want [3]; unknowns=%+v", validLines, validReport.Run.Unknowns)
		}
		if validReport.Run.Unknowns.Causes["call arguments do not match parameters"] != 0 {
			t.Fatalf("valid helper call-mismatch unknowns = %+v, want 0", validReport.Run.Unknowns)
		}

		invalidSrc := `def test_case(xs):
    def helper(a, b):
        assert "ok".startswith("")
    helper(*xs, a=2)
`
		invalidReport := scanPythonSpreadReport(t, plan, invalidSrc)
		for _, g := range invalidReport.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" {
					t.Fatalf("impossible spread call emitted helper T405 at %+v", f.Span)
				}
			}
		}
		if invalidReport.Run.Unknowns.Causes["call arguments do not match parameters"] != 1 {
			t.Fatalf("impossible spread call expected call-mismatch cause=1, got %+v", invalidReport.Run.Unknowns)
		}
	})
}
