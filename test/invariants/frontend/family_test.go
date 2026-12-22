package frontend_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/frontend"
)

var tree = map[string]string{
	"internal/engine/engine.go":               "package engine\n\nfunc Scan() {}\n",
	"internal/graph/model.go":                 "package graph\n\ntype Test struct{ Name string }\n",
	"internal/graph/frameworks/frameworks.go": "package frameworks\n\ntype Binding struct{ Kind, Value, Role string }\n",
}

func TestCodeDoesNotBranchOnASurface(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, frontend.Family, "code-does-not-branch-on-a-surface"))
	for name, tc := range map[string]struct {
		body string
		want snibtest.Outcome
		n    int
	}{
		"comparison":           {`return lang == "py"`, snibtest.Violates, 1},
		"switch":               {`switch lang { case "go", "rs": return true }; return false`, snibtest.Violates, 2},
		"named constant":       {`const python = "p" + "y"; return lang != python`, snibtest.Violates, 1},
		"other string":         {`return lang == "python"`, snibtest.Passes, 0},
		"surface name as data": {`names := []string{"py"}; return len(names) > 0`, snibtest.Passes, 0},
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
				snibtest.ExpectSite(t, res.Violations, "internal/engine/branch.go", 3, "internal/engine")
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
	}{
		"role compared":     {`return b.Role == "tape"`, snibtest.Violates},
		"role asked for":    {`return Role("tape")`, snibtest.Violates},
		"two rows compared": {`return b.Role == c.Role`, snibtest.Passes},
		"other field":       {`return b.Kind == "tape"`, snibtest.Passes},
		"role is not set":   {`return b.Role == ""`, snibtest.Passes},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, map[string]string{
				"internal/graph/link.go": "package graph\n\ntype row struct{ Kind, Role string }\n\nfunc Role(string) bool { return false }\n\nfunc link(b, c row) bool { " + tc.body + " }\n",
			}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			if tc.want == snibtest.Passes {
				snibtest.Expect(t, res, tc.want, 0)
				return
			}
			snibtest.Expect(t, res, tc.want, 1)
			snibtest.ExpectSite(t, res.Violations, "internal/graph/link.go", 7, "internal/graph")
		})
	}
}
