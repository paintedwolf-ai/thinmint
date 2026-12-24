package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func t621Findings(r *engine.Report) []engine.Finding {
	var out []engine.Finding
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T621" {
				out = append(out, f)
			}
		}
	}
	return out
}

// An unknown call that reaches nothing the claim is about withholds
// nothing, and the witness names it as assumed to return. Passing the
// iterable or an alias of it, or a nonempty check, defeats the claim.
func TestPathClaimsSurviveUnrelatedUnknownCalls(t *testing.T) {
	type surface struct {
		path, file                       string
		opaque, reachIterable, reachElem string
		alias, guard                     string
		assumed                          string
	}
	surfaces := []surface{
		{"rows_test.go", "package p\nimport (\n\t\"os\"\n\t\"testing\"\n)\nfunc fetch() []string { return os.Args[1:] }\nfunc TestRows(t *testing.T) {\n\t%s\n\trows := fetch()\n\t%s\n\tfor _, row := range rows {\n\t\t%s\n\t\tif row != \"ok\" { t.Fatal() }\n\t}\n}\n",
			`prepare("start")`, `inspect(rows)`, `inspect(row)`, "alias := rows; inspect(alias)", "if len(rows) == 0 { t.Fatal() }", "prepare"},
		{"test_rows.py", "import sys\ndef fetch():\n    return sys.argv[1:]\ndef test_rows():\n    %s\n    rows = fetch()\n    %s\n    for row in rows:\n        %s\n        assert row\n",
			`setup("start")`, `inspect(rows)`, `inspect(row)`, "alias = rows; inspect(alias)", "assert len(rows) > 0", "setup"},
		{"rows.rs", "#[test]\nfn rows() {\n    %s;\n    let rows = fetch();\n    %s;\n    for row in rows {\n        %s;\n        assert!(row.valid());\n    }\n}\n",
			`setup(1)`, `inspect(&rows)`, `inspect(&row)`, "let alias = &rows; inspect(alias)", "assert_ne!(rows.len(), 0)", "setup"},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		surfaces = append(surfaces, surface{"rows_loop.test." + ext, "import { test, expect } from \"vitest\";\ntest(\"rows\", () => {\n  %s;\n  const rows = fetch();\n  %s;\n  for (const row of rows) {\n    %s;\n    expect(row).toBeTruthy();\n  }\n});\n",
			`setup(1)`, `inspect(rows)`, `inspect(row)`, "const alias = rows; inspect(alias)", "expect(rows.length).toBeGreaterThan(0)", "setup"})
	}
	for _, s := range surfaces {
		build := func(before, after, inside string) map[string]string {
			return map[string]string{s.path: fmt.Sprintf(s.file, before, after, inside)}
		}
		noop := map[string]string{"go": "_ = 0", "py": "pass", "rs": "let _ = 0", "js": "void 0", "ts": "void 0", "tsx": "void 0"}[strings.TrimPrefix(s.path[strings.LastIndex(s.path, "."):], ".")]
		if _, isWaiting := language.WaitingFor(s.path); isWaiting {
			r := lossScan(t, nil, build(s.opaque, noop, noop))
			if len(r.Groups) != 0 {
				t.Fatalf("%s: waiting surface must emit 0 groups, got %+v", s.path, r.Groups)
			}
			if !slices.ContainsFunc(r.Run.Warnings, func(w string) bool { return strings.Contains(w, "not supported yet") }) {
				t.Fatalf("%s: expected 'not supported yet' warning, got %v", s.path, r.Run.Warnings)
			}
			continue
		}
		cases := []struct {
			name  string
			files map[string]string
			hit   bool
		}{
			{"unrelated unknown call", build(s.opaque, noop, noop), true},
			{"iterable passed", build(s.opaque, s.reachIterable, noop), false},
			{"alias passed", build(s.opaque, s.alias, noop), false},
			{"element passed", build(s.opaque, noop, s.reachElem), true}, // without a round nothing gets it
			{"nonempty check", build(s.opaque, s.guard, noop), false},
		}
		for _, c := range cases {
			r := lossScan(t, nil, c.files)
			found := t621Findings(r)
			if (len(found) > 0) != c.hit {
				t.Fatalf("%s %s: T621 %v, groups %+v", s.path, c.name, len(found) > 0, r.Groups)
			}
			if c.hit && !slices.ContainsFunc(found[0].Assumed, func(a graph.Assumption) bool {
				return a.Name == s.assumed && a.Span.Line > 0 && a.Reason != ""
			}) {
				t.Fatalf("%s: structured assumptions do not name %q: %+v", s.path, s.assumed, found[0].Assumed)
			}
		}
	}
}

// A loop inside an unknown context manager gets no path claim, and a
// declaration unknown withholds everything.
func TestWiderUnknownsWithholdPathClaims(t *testing.T) {
	head := "import sys\ndef fetch(*args):\n    return sys.argv[1:]\n"
	weak := head + "def test_rows():\n    rows = fetch()\n    for row in rows:\n        assert row\n"
	managed := head + "def test_rows():\n    with opened():\n        rows = fetch()\n        for row in rows:\n            assert row\n"
	rows := "import pytest\n" + head + "@pytest.mark.parametrize('n', SOURCE)\ndef test_rows(n):\n    rows = fetch(n)\n    for row in rows:\n        assert row\n"
	if len(t621Findings(lossScan(t, nil, map[string]string{"test_rows.py": weak}))) == 0 {
		t.Fatal("control lost T621")
	}
	for name, src := range map[string]string{"context manager": managed, "ambiguous rows": rows} {
		r := lossScan(t, nil, map[string]string{"test_rows.py": src})
		if len(t621Findings(r)) != 0 {
			t.Fatalf("%s: T621 escaped a wider unknown", name)
		}
	}
}

// Every rule that required a complete declaration now states the support it
// needs. A literal-only opaque call keeps the claim; passing the subject to
// it withholds the claim.
func TestCompleteDeclarationRulesUseNarrowSupport(t *testing.T) {
	for _, c := range []struct {
		rule, weak, opaque, reaching string
	}{
		{"T633", "x = bump(3)\nassert x > 1\nassert x >= 2", "prepare(1)", "prepare(x)"},
		{"T625", "rows = fetch()\nassert not any(row < 1 for row in rows)", "prepare(1)", "prepare(rows)"},
	} {
		for opaque, want := range map[string]bool{c.opaque: true, c.reaching: false} {
			body := strings.Replace(c.weak, "\n", "\n"+opaque+"\n", 1)
			src := "from lib import bump\n\ndef test_case():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
			r := lossScan(t, nil, map[string]string{"lib.py": "def bump(n):\n    return n + 1\n", "test_case.py": src})
			if got := slices.ContainsFunc(r.Groups, func(g *engine.Group) bool {
				return slices.ContainsFunc(g.Findings, func(f engine.Finding) bool { return f.Rule.ID == c.rule })
			}); got != want {
				t.Fatalf("%s with %s: reported %v", c.rule, opaque, got)
			}
		}
	}
}

// A Testify assertion used as a condition is a check, and its false branch
// has already failed. A plain condition is still a conditional bypass.
func TestAssertionGuardIsACheck(t *testing.T) {
	const file = `package p

import (
	"testing"

	"github.com/stretchr/testify/%s"
)

func TestGuard(t *testing.T) {
	got := compute(3)
	if %s {
		assert.Equal(t, 3, other(got))
	}
}
`
	for _, c := range []struct {
		pkg, guard string
		bypass     bool
	}{
		{"assert", "assert.Equal(t, 2, got)", false},
		{"assert", "got == 2", true},
	} {
		r := lossScan(t, nil, map[string]string{
			"calc.go":       "package p\n\nfunc compute(x int) int { return x - 1 }\n\nfunc other(x int) int { return x + 1 }\n",
			"guard_test.go": fmt.Sprintf(file, c.pkg, c.guard),
		})
		bypass := slices.ContainsFunc(r.Groups, func(g *engine.Group) bool {
			return slices.ContainsFunc(g.Findings, func(f engine.Finding) bool { return f.Rule.ID == "T622" })
		})
		if bypass != c.bypass {
			t.Fatalf("if %s: T622 %v", c.guard, bypass)
		}
	}
}
