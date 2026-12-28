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

func scanPythonRuleIDs(t *testing.T, plan *query.Plan, source string) []string {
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
	var ids []string
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if !slices.Contains(ids, f.Rule.ID) {
				ids = append(ids, f.Rule.ID)
			}
		}
	}
	return ids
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scanPythonRuleIDs(t, plan, tc.source)
			hasT405 := slices.Contains(got, "T405")
			if hasT405 != tc.wantRule {
				t.Fatalf("rules=%v (hasT405=%t), want hasT405=%t", got, hasT405, tc.wantRule)
			}
		})
	}
}
