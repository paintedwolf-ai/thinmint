package frontend_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/frontend"
)

var tree = map[string]string{
	"internal/engine/engine.go": "package engine\n\nfunc Scan() {}\n",
	"internal/graph/model.go": `package graph

type adapter struct{ name string }
type source struct{ data []byte }
type builder struct{ depth int }
type unit struct{ body string }
type module struct{ base }
type base struct{ globals int }

type Test struct{ Name string }
`,
	"internal/graph/model_test.go":        "package graph\n\nvar _ = Test{}\n",
	"internal/graph/settlement/settle.go": "package settlement\n\nfunc Settle() {}\n",
	"internal/graph/frameworks/frameworks.go": `package frameworks

type Table struct{ Framework string; Extra int }
type Binding struct{ Kind, Value string; Role string }
type Entry struct{ Effect string; Fatal bool }
`,
}

func TestPartsNeedADestination(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, frontend.Family, "front-end-parts-have-a-destination"))
	accounted := rule
	for _, key := range []string{
		"field:adapter.name", "field:source.data", "field:builder.depth", "field:unit.body",
		"field:module.base", "field:base.globals", "file:internal/graph/model.go", "test:internal/graph/model_test.go",
		"key:Table.Extra", "key:Binding.Role", "key:Entry.Fatal",
	} {
		accounted.Exempt = append(accounted.Exempt, invariants.Exemption{Key: key, Reason: "LC08: engine, somewhere"})
	}
	check := func(name string, files map[string]string, want snibtest.Outcome, sites ...string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := snibtest.Fixture(t, invariants.Layout, "", snibtest.With(tree, files))
			defer c.Close()
			res := invariants.Evaluate(c, accounted)
			snibtest.Expect(t, res, want, len(sites))
			for _, site := range sites {
				at, key, _ := strings.Cut(site, " ")
				file, line, _ := strings.Cut(at, ":")
				n, err := strconv.Atoi(line)
				if err != nil {
					t.Fatal(err)
				}
				snibtest.ExpectSite(t, res.Violations, file, n, key)
			}
		})
	}
	check("every part accounted for", nil, snibtest.Passes)
	check("types and files of the fact model are not parts", map[string]string{
		"internal/graph/facts.go": "package graph\n\ntype span struct{ test *Test }\n",
	}, snibtest.Passes)
	check("new hook", map[string]string{
		"internal/graph/model.go": strings.Replace(tree["internal/graph/model.go"], "adapter struct{ name string }", "adapter struct{ name string; hook func() }", 1),
	}, snibtest.Violates, "internal/graph/model.go:3 field:adapter.hook")
	check("new type holding a record, and its file", map[string]string{
		"internal/graph/extra.go": "package graph\n\ntype lowerer struct{ units []*unit }\n",
	}, snibtest.Violates, "internal/graph/extra.go:3 type:lowerer", "internal/graph/extra.go:1 file:internal/graph/extra.go")
	check("test of unexported code", map[string]string{
		"internal/graph/extra_test.go": "package graph\n\nvar _ = unit{}\n",
	}, snibtest.Violates, "internal/graph/extra_test.go:1 test:internal/graph/extra_test.go")
	check("new table key", map[string]string{
		"internal/graph/frameworks/frameworks.go": strings.Replace(tree["internal/graph/frameworks/frameworks.go"], "Fatal bool", "Fatal, Short bool", 1),
	}, snibtest.Violates, "internal/graph/frameworks/frameworks.go:5 key:Entry.Short")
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
				snibtest.ExpectSite(t, res.Violations, "internal/engine/branch.go", 3, "branch:internal/engine/branch.go:branch")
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
			snibtest.ExpectSite(t, res.Violations, "internal/graph/link.go", 7, "role:internal/graph/link.go:tape")
		})
	}
}

func TestLedgerRowsAreClosed(t *testing.T) {
	t.Parallel()
	const header = "item\tdestination\tinto\tcard\n"
	for name, tc := range map[string]struct {
		row string
		ok  bool
	}{
		"complete":             {"field:a.b\tengine\tresolver\tLC08", true},
		"known escape":         {"field:a.b\tescape\trust_token_tree\tLC08", true},
		"unknown escape":       {"field:a.b\tescape\tjava_code\tLC08", false},
		"unknown destination":  {"field:a.b\tlater\tresolver\tLC08", false},
		"no place":             {"field:a.b\tengine\t \tLC08", false},
		"card that keeps code": {"field:a.b\tengine\tresolver\tLC09", false},
	} {
		if _, err := frontend.ParseLedger(header + tc.row); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
