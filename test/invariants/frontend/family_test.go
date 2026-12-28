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
		src  string
		want snibtest.Outcome
		n    int
		line int
	}{
		"comparison":           {"package engine\n\nfunc branch(lang string) bool { return lang == \"py\" }\n", snibtest.Violates, 1, 3},
		"switch":               {"package engine\n\nfunc branch(lang string) bool { switch lang { case \"go\", \"rs\": return true }; return false }\n", snibtest.Violates, 2, 3},
		"named constant":       {"package engine\n\nfunc branch(lang string) bool { const python = \"p\" + \"y\"; return lang != python }\n", snibtest.Violates, 1, 3},
		"strings.EqualFold":    {"package engine\n\nimport \"strings\"\n\nfunc branch(lang string) bool { return strings.EqualFold(lang, \"py\") }\n", snibtest.Violates, 1, 5},
		"slices.Contains set":  {"package engine\n\nimport \"slices\"\n\nfunc branch(lang string) bool { return slices.Contains([]string{\"ts\", \"tsx\"}, lang) }\n", snibtest.Violates, 2, 5},
		"map literal lookup":   {"package engine\n\nfunc branch(lang string) bool { return map[string]bool{\"py\": true}[lang] }\n", snibtest.Violates, 1, 3},
		"other string":         {"package engine\n\nfunc branch(lang string) bool { return lang == \"python\" }\n", snibtest.Passes, 0, 0},
		"surface name as data": {"package engine\n\nfunc branch(lang string) bool { names := []string{\"py\"}; return len(names) > 0 }\n", snibtest.Passes, 0, 0},
		"map literal as data":  {"package engine\n\nfunc branch(lang string) bool { m := map[string]int{\"py\": 1}; return len(m) > 0 }\n", snibtest.Passes, 0, 0},
		"slice index by int":   {"package engine\n\nfunc branch(i int) string { return []string{\"py\", \"go\"}[i] }\n", snibtest.Passes, 0, 0},
		"unrelated EqualFold":  {"package engine\n\ntype helper struct{}\nfunc (helper) EqualFold(a, b string) bool { return false }\nfunc branch(lang string) bool { return (helper{}).EqualFold(lang, \"py\") }\n", snibtest.Passes, 0, 0},
		"unrelated Contains":   {"package engine\n\ntype helper struct{}\nfunc (helper) Contains(s []string, v string) bool { return false }\nfunc branch(lang string) bool { return (helper{}).Contains([]string{\"py\"}, lang) }\n", snibtest.Passes, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, map[string]string{
				"internal/engine/branch.go": tc.src,
			}))
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, tc.want, tc.n)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, res.Violations, "internal/engine/branch.go", tc.line, "internal/engine")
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
		"role compared":          {`return b.Role == "tape"`, snibtest.Violates},
		"role asked for":         {`return Role("tape")`, snibtest.Violates},
		"two rows compared":      {`return b.Role == c.Role`, snibtest.Passes},
		"other field":            {`return b.Kind == "tape"`, snibtest.Passes},
		"role is not set":        {`return b.Role == ""`, snibtest.Passes},
		"operand role":           {`return o.Role == frameworks.AsExpected || frameworks.AsExpected != o.Role`, snibtest.Passes},
		"aliased operand role":   {`type roleAlias = frameworks.Role; const expected roleAlias = "expected"; return o.Role == expected`, snibtest.Passes},
		"operand role in switch": {`switch o.Role { case frameworks.AsExpected: return true }; return false`, snibtest.Passes},
		"operand role as a text": {`return o.Role == "expected"`, snibtest.Violates},
		"text made a role":       {`return frameworks.Role("expected") != ""`, snibtest.Violates},
		"chain compared":         {`return b.Chain == "expect"`, snibtest.Violates},
		"chain in a constant":    {`const name = "expect"; return b.Chain == name`, snibtest.Violates},
		"group compared":         {`return b.Group == "other"`, snibtest.Violates},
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
			snibtest.ExpectSite(t, res.Violations, "internal/graph/link.go", 11, "internal/graph")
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
		line      int // of the reason that is reported, if any
	}{
		"listed":                      {"internal/graph/lifecycle", use + listed + returned + "Mark }\n", 0},
		"listed by checks":            {"internal/graph/checks", use + listed + returned + "Mark }\n", 0},
		"text where it is made":       {"internal/graph/lifecycle", use + returned + "\"no plugin acts on it\" }\n", 5},
		"second list":                 {"internal/graph/lifecycle", use + listed + "const Other resolve.Assumes = \"other\"\n", 7},
		"package that may not assume": {"internal/graph/lower", use + listed, 5},
		"conversion":                  {"internal/graph/lower", use + "func Why(s string) resolve.Assumes { return resolve.Assumes(s) }\n", 5},
		"alias conversion":            {"internal/graph/lower", use + "type A = resolve.Assumes\nfunc Why(s string) resolve.Assumes { return A(s) }\n", 6},
		"alias const":                 {"internal/graph/lower", use + "type A = resolve.Assumes\nconst Mark A = \"hidden\"\n", 6},
		"sole function-local const":   {"internal/graph/lifecycle", use + "func Why() resolve.Assumes { const local resolve.Assumes = \"hidden\"; return local }\n", 5},
		"reason that is passed on":    {"internal/graph/lower", use + returned + "resolve.CodeRan }\n", 0},
		"legal forwarding":            {"internal/graph/lower", use + "func Forward(a resolve.Assumes) resolve.Assumes { return a }\n", 0},
		"no reason":                   {"internal/graph/lower", use + "func None(a resolve.Assumes) bool { return a == \"\" }\n", 0},
		"text of its own":             {"internal/graph/lower", "const Mark = \"no plugin acts on it\"\n", 0},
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
			snibtest.ExpectSite(t, res.Violations, tc.pkg+"/why.go", tc.line, tc.pkg)
		})
	}
}
