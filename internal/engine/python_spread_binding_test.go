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
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f("ok", **{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "duplicate positional and literal mapping spread without kwargs",
			source: `def f(a=1):
    return 1

def test_case():
    assert f("ok", **{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "duplicate positional and escaped key in literal mapping spread",
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f("ok", **{"\x61": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "unexpected literal mapping spread key without kwargs",
			source: `def f(a=1):
    return 1

def test_case():
    assert f("ok", **{"b": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "duplicate key across two mapping spreads",
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f(**{"a": 1}, **{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "duplicate explicit keyword and mapping spread",
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f(a=1, **{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "single mapping literal collapses duplicate keys",
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f(**{"a": 1, "a": 2}) == 1
`,
			wantRule: true,
		},
		{
			name: "distinct literal mapping spread key with kwargs",
			source: `def f(a=1, **kw):
    return 1

def test_case():
    assert f("ok", **{"b": 2}) == 1
`,
			wantRule: true,
		},
		{
			name: "opaque mapping spread with kwargs remains valid control",
			source: `def f(a=1, **kw):
    return 1

def test_case(d):
    assert f("ok", **d) == 1
`,
			wantRule: true,
		},
		{
			name: "positional-only parameter allows same key in kwargs spread",
			source: `def f(a=1, /, **kw):
    return 1

def test_case():
    assert f("ok", **{"a": 2}) == 1
`,
			wantRule: true,
		},
		{
			name: "positional-only parameter rejects same key without kwargs",
			source: `def f(a=1, /):
    return 1

def test_case():
    assert f("ok", **{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "bound receiver rejects duplicate self in mapping spread",
			source: `class C:
    def m(self, **kw):
        return 1

def test_case():
    assert C().m(**{"self": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "positional-only receiver allows self key in kwargs spread",
			source: `class C:
    def m(self, /, **kw):
        return 1

def test_case():
    assert C().m(**{"self": 2}) == 1
`,
			wantRule: true,
		},
		{
			name: "known empty mapping spread cannot satisfy required parameter",
			source: `def f(a):
    return 1

def test_case():
    assert f(**{}) == 1
`,
			wantRule: false,
		},
		{
			name: "opaque mapping spread may satisfy required parameter",
			source: `def f(a):
    return 1

def test_case(d):
    assert f(**d) == 1
`,
			wantRule: true,
		},
		{
			name: "known empty mapping spread preserves compatible default",
			source: `def f(a=1):
    return a

def test_case():
    assert f(**{}) == 1
`,
			wantRule: true,
		},
		{
			name: "disjoint literal mapping spread preserves compatible default",
			source: `def f(a=1, **kw):
    return a

def test_case():
    assert f(**{"b": 2}) == 1
`,
			wantRule: true,
		},
		{
			name: "overriding literal mapping spread does not assume default value",
			source: `def f(a=1, **kw):
    return a

def test_case():
    assert f(**{"a": 2}) == 1
`,
			wantRule: false,
		},
		{
			name: "opaque mapping spread does not assume default value",
			source: `def f(a=1, **kw):
    return a

def test_case(d):
    assert f(**d) == 1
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
