package frontend_test

import (
	"path"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/frontend"
)

var tree = map[string]string{
	"internal/engine/engine.go":         "package engine\n\nfunc Scan() {}\n",
	"internal/graph/model.go":           "package graph\n\ntype Test struct{ Name string }\n",
	"internal/frameworks/frameworks.go": "package frameworks\n\ntype Set struct{}\n",
	"internal/frameworks/source.go":     "package frameworks\n\ntype Role string\n\nconst AsExpected Role = \"expected\"\n",
}

func TestCodeDoesNotBranchOnASurface(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, frontend.Family, "code-does-not-branch-on-a-surface"))
	for name, tc := range map[string]struct {
		body string
		want snibtest.Outcome
		n    int
		col  int
	}{
		"comparison":           {`return lang == "py"`, snibtest.Violates, 1, 48},
		"switch":               {`switch lang { case "go", "rs": return true }; return false`, snibtest.Violates, 2, 52},
		"named constant":       {`const python = "p" + "y"; return lang != python`, snibtest.Violates, 1, 74},
		"other string":         {`return lang == "python"`, snibtest.Passes, 0, 0},
		"surface name as data": {`names := []string{"py"}; return len(names) > 0`, snibtest.Passes, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, map[string]string{
				"internal/engine/branch.go": "package engine\n\nfunc branch(lang string) bool { " + tc.body + " }\n",
			}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, tc.want, tc.n)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, res.Violations, "internal/engine/branch.go", 3, tc.col, invariants.ID{Call: "surface_branches", Finding: "surface_comparison", Key: "internal/engine"})
			}
		})
	}
}

func TestTableLinksAreNotInterpreted(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, frontend.Family, "table-links-are-not-interpreted"))
	for name, tc := range map[string]struct {
		body string
		want snibtest.Outcome
		col  int
	}{
		"role compared":          {`return b.Role == "tape"`, snibtest.Violates, 56},
		"role asked for":         {`return Role("tape")`, snibtest.Violates, 51},
		"two rows compared":      {`return b.Role == c.Role`, snibtest.Passes, 0},
		"other field":            {`return b.Kind == "tape"`, snibtest.Passes, 0},
		"role is not set":        {`return b.Role == ""`, snibtest.Passes, 0},
		"operand role":           {`return o.Role == frameworks.AsExpected || frameworks.AsExpected != o.Role`, snibtest.Passes, 0},
		"operand role in switch": {`switch o.Role { case frameworks.AsExpected: return true }; return false`, snibtest.Passes, 0},
		"operand role as a text": {`return o.Role == "expected"`, snibtest.Violates, 56},
		"text made a role":       {`return frameworks.Role("expected") != ""`, snibtest.Violates, 62},
		"chain compared":         {`return b.Chain == "expect"`, snibtest.Violates, 57},
		"chain in a constant":    {`const name = "expect"; return b.Chain == name`, snibtest.Violates, 80},
		"group compared":         {`return b.Group == "other"`, snibtest.Violates, 57},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, map[string]string{
				"internal/graph/link.go": "package graph\n\nimport \"example.com/fixture/internal/frameworks\"\n\ntype row struct{ Kind, Role, Chain, Group string }\n\ntype operand struct{ Role frameworks.Role }\n\nfunc Role(string) bool { return false }\n\nfunc link(b, c row, o operand) bool { " + tc.body + " }\n",
			}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			if tc.want == snibtest.Passes {
				snibtest.Expect(t, res, tc.want, 0)
				return
			}
			snibtest.Expect(t, res, tc.want, 1)
			snibtest.ExpectSite(t, res.Violations, "internal/graph/link.go", 11, tc.col, invariants.ID{Call: "table_links", Finding: "interpreted_role", Key: "internal/graph"})
		})
	}
}

func TestAssumptionsAreListed(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, frontend.Family, "assumptions-are-listed"))
	const (
		use      = "import \"example.com/fixture/internal/syntax/resolve\"\n\n"
		listed   = "const Mark resolve.Assumes = \"no plugin acts on it\"\n\n"
		returned = "func Why() resolve.Assumes { return "
	)
	for name, tc := range map[string]struct {
		pkg, body string
		line, col int // of the reason that is reported, if any
		finding   string
	}{
		"listed":                      {"internal/graph/lifecycle", use + listed + returned + "Mark }\n", 0, 0, ""},
		"listed by checks":            {"internal/graph/checks", use + listed + returned + "Mark }\n", 0, 0, ""},
		"text where it is made":       {"internal/graph/lifecycle", use + returned + "\"no plugin acts on it\" }\n", 5, 37, "unlisted_reason"},
		"second list":                 {"internal/graph/lifecycle", use + listed + "const Other resolve.Assumes = \"other\"\n", 7, 31, "duplicate_list"},
		"package that may not assume": {"internal/graph/lower", use + listed, 5, 30, "disallowed_package"},
		"conversion":                  {"internal/graph/lower", use + "func Why(s string) resolve.Assumes { return resolve.Assumes(s) }\n", 5, 45, "disallowed_package"},
		"reason that is passed on":    {"internal/graph/lower", use + returned + "resolve.CodeRan }\n", 0, 0, ""},
		"no reason":                   {"internal/graph/lower", use + "func None(a resolve.Assumes) bool { return a == \"\" }\n", 0, 0, ""},
		"text of its own":             {"internal/graph/lower", "const Mark = \"no plugin acts on it\"\n", 0, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, map[string]string{
				"internal/syntax/resolve/assume.go": "package resolve\n\ntype Assumes string\n\nconst CodeRan Assumes = \"the code ran\"\n",
				tc.pkg + "/why.go":                  "package " + path.Base(tc.pkg) + "\n\n" + tc.body,
			}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			if tc.line == 0 {
				snibtest.Expect(t, res, snibtest.Passes, 0)
				return
			}
			snibtest.Expect(t, res, snibtest.Violates, 1)
			snibtest.ExpectSite(t, res.Violations, tc.pkg+"/why.go", tc.line, tc.col, invariants.ID{Call: "assumptions", Finding: tc.finding, Key: tc.pkg})
		})
	}
}
