package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	lowering "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestFindingOnAssumedProduction finds a dropped comparison of a result. That the
// function belongs to production is certain if production imports it.
func TestFindingOnAssumedProduction(t *testing.T) {
	const pyTest = "from tests.helpers import total\n\n\ndef test_a():\n    total() == 3\n"
	const goTest = "package shop\n\nimport (\n\t\"testing\"\n\n\t\"m/helpers\"\n)\n\nfunc TestA(t *testing.T) {\n\tif helpers.Total() != 3 {\n\t\tt.Log(\"other\")\n\t}\n}\n"
	py := map[string]string{"tests/__init__.py": "", "tests/helpers.py": "def total():\n    return 3\n", "tests/test_a.py": pyTest}
	constant := map[string]string{
		"tests/__init__.py": "", "tests/helpers.py": "OWN = 3\n", "shop/__init__.py": "", "shop/prices.py": "LIMIT = 3\n",
		"tests/test_shop.py": "from shop.prices import LIMIT\nfrom tests.helpers import OWN\n\n\ndef test_price():\n    known = [OWN]\n    assert LIMIT > 0\n    4 in known\n",
	}
	golang := map[string]string{"go.mod": "module m\n", "helpers/helpers.go": "package helpers\n\nfunc Total() int { return 3 }\n", "shop/shop_test.go": goTest}
	for name, c := range map[string]struct {
		files, more map[string]string
		assumed     bool
	}{
		"python, only tests import it":       {py, nil, true},
		"python, production too":             {py, map[string]string{"run.py": "from tests.helpers import total\n"}, false},
		"python, a constant":                 {constant, nil, true},
		"python, a constant, production too": {constant, map[string]string{"run.py": "from tests.helpers import OWN\n"}, false},
		"go, only tests import it":           {golang, nil, true},
		"go, production too":                 {golang, map[string]string{"main.go": "package main\n\nimport \"m/helpers\"\n\nfunc main() { helpers.Total() }\n"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{}
			for _, some := range []map[string]string{c.files, c.more} {
				for path, source := range some {
					files[path] = source
				}
			}
			rep := gatedBy(t, "T408", files)
			if len(rep.Groups) != 1 || len(rep.Groups[0].Findings) != 1 {
				t.Fatalf("groups %+v", rep.Groups)
			}
			f := rep.Groups[0].Findings[0]
			if !c.assumed {
				if len(f.Assumed) != 0 || len(rep.GateFindings(false)) != 1 {
					t.Errorf("a certain finding assumes %v and %d gate", f.Assumed, len(rep.GateFindings(false)))
				}
				return
			}
			if len(f.Assumed) != 1 || !strings.Contains(f.Assumed[0].Name, "helpers") {
				t.Errorf("the finding assumes %+v", f.Assumed)
			}
			if gating := rep.GateFindings(false); len(gating) != 0 {
				t.Errorf("a finding on an assumption gates: %+v", gating)
			}
		})
	}
}

// gatedBy evaluates a rule, as one that gates, for each test of some files.
func gatedBy(t *testing.T, id string, files map[string]string) *Report {
	t.Helper()
	var modules []query.Source
	for _, dir := range []string{"../../rules", "../../predicates"} {
		some, err := query.LoadModules(dir)
		if err != nil {
			t.Fatal(err)
		}
		modules = append(modules, some...)
	}
	plan, err := query.Compile(modules, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for i := range plan.Rules {
		plan.Rules[i].Gate = plan.Rules[i].ID == id
	}
	var trees []*syntax.Tree
	support := map[string][]byte{}
	for path, source := range files {
		surface, ok := language.ForPath(path)
		if !ok {
			support[path] = []byte(source)
			continue
		}
		tree, err := syntax.Parse(path, surface, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	l := lowering.New(resolve.New(trees, support, set, nil), set, support)
	rep := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	for _, tree := range trees {
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range tests {
			a := newArena()
			a.fileTests, a.domains = tests, fileDomains(tests)
			g := &Group{Declaration: one.Span, Test: one.Name}
			res, err := plan.EvalRule(id, "test", fields{"test": a.wrap(one)}, a.fact)
			if err != nil {
				t.Fatal(err)
			}
			rep.collect(g, a, res)
			if len(g.Findings) > 0 {
				rep.Groups = append(rep.Groups, g)
			}
		}
	}
	return rep
}
