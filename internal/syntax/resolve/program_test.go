package resolve

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// broken is a table that panics on one name.
type broken struct{ rows }

func (b broken) Ambient(_, name string) bool {
	if name == "boom" {
		panic("no such name")
	}
	return false
}

// A file that cannot be linked counts as one that was not read. The others keep
// their answers.
func TestFileThatCannotBeLinked(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"go.mod":  "module ex.com/m\n",
		"a.go":    "package m\n\nfunc own() {}\n\nfunc F() {\n\town() //1\n\tother() //2\n}\n",
		"b/b.go":  "package b\n\nimport \"x.org/check\"\n\nfunc G() { check.Do(); boom.Do() }\n",
		"c/c.go":  "package c\n\nimport \"ex.com/m/b\"\n\nfunc H() {\n\tb.G() //3\n}\n",
		"b/ok.go": "package b\n\nfunc G2() {}\n",
	}
	trees, support := parsed(t, files)
	p := New(trees, support, broken{}, nil)
	if failed := p.Failed(); len(failed) != 1 || !strings.Contains(failed["b/b.go"], "no such name") {
		t.Fatalf("failed: %v", failed)
	}
	expect(t, p, "a.go", []want{{"//1", "own", "a.go:3 function"}, {"//2", "other", "unknown"}})
	expect(t, p, "c/c.go", []want{{"//3", "b.G", "unknown"}})

	files["b/b.go"] = strings.Replace(files["b/b.go"], "boom", "calm", 1)
	trees, support = parsed(t, files)
	p = New(trees, support, broken{}, nil)
	if failed := p.Failed(); len(failed) != 0 {
		t.Fatalf("failed: %v", failed)
	}
	expect(t, p, "c/c.go", []want{{"//3", "b.G", "b.go:5 function"}})
}

// Files that pass on each other's names are asked once for each name, however
// many ways lead to them.
func TestWildcardsInACircle(t *testing.T) {
	t.Parallel()
	const many = 14
	files := map[string]string{"t.py": "from m_0 import *\nhas()  #1\nnone()  #2\n"}
	for i := range many {
		var b strings.Builder
		for j := range many {
			if i != j {
				fmt.Fprintf(&b, "from m_%d import *\n", j)
			}
		}
		if i == 5 {
			b.WriteString("def has(): pass\n")
		}
		files[fmt.Sprintf("m_%d.py", i)] = b.String()
	}
	p := project(t, nil, files)
	for _, w := range []want{{"#1", "has", "m_5.py:14 function"}, {"#2", "none", "unknown"}} {
		q := p.query()
		if got := said(q.identity(at(t, p, "t.py", w.mark, w.text))); got != w.is {
			t.Errorf("%s: got %s, want %s", w.text, got, w.is)
		}
		if q.most > 40*many {
			t.Errorf("%s took %d questions", w.text, q.most)
		}
	}
}

// A name that comes round a circle of files from one that is asked late counts
// as much as one that is asked first.
func TestWildcardsInTwoCircles(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"t.py": "from a import *\ng()  #1\n",
		"a.py": "from c import *\nfrom b import *\n",
		"b.py": "from d import *\nfrom c import *\n",
		"c.py": "from b import *\n",
		"d.py": "def g(): pass\n",
	})
	expect(t, p, "t.py", []want{{"#1", "g", "d.py:1 function"}})
	expect(t, p, "c.py", nil)
}

// A runner puts the directory of a test on the search path. One further up is
// searched only if something says so.
func TestDirectoryAroundTheFile(t *testing.T) {
	t.Parallel()
	const helper = "def helper(): pass\n"
	for name, c := range map[string]struct {
		files   map[string]string
		at      string
		assumed bool
	}{
		"nothing says so":              {nil, "tests/t.py", true},
		"further down":                 {nil, "tests/unit/t.py", true},
		"beside the package":           {nil, "t.py", false},
		"in the package":               {map[string]string{"pkg/tests/__init__.py": ""}, "pkg/tests/t.py", false},
		"tests that are a package":     {map[string]string{"tests/__init__.py": ""}, "tests/t.py", false},
		"a manifest of the project":    {map[string]string{"pyproject.toml": "[project]\nname = \"pkg\"\n"}, "tests/t.py", true},
		"a manifest that builds":       {map[string]string{"pyproject.toml": "[build-system]  # how\n"}, "tests/t.py", true},
		"a manifest for tools only":    {map[string]string{"pyproject.toml": "# [project]\n[tool.ruff]\n"}, "tests/t.py", true},
		"an older manifest":            {map[string]string{"setup.cfg": "[metadata]\nname = pkg\n"}, "tests/t.py", true},
		"an older one for tools only":  {map[string]string{"setup.cfg": "[flake8]\n"}, "tests/t.py", true},
		"a script that installs":       {map[string]string{"setup.py": "import setuptools\n"}, "tests/t.py", true},
		"a manifest of something else": {map[string]string{"tools/pyproject.toml": "[project]\n"}, "tests/t.py", true},
	} {
		for _, start := range []string{"__init__.py", ""} { // a directory without one is a package too
			for _, source := range []string{"from pkg.util import helper\nhelper()  #1\n", "from pkg import util\nutil.helper()  #1\n"} {
				files := map[string]string{"pkg/util.py": helper, c.at: source}
				if start != "" {
					files["pkg/"+start] = ""
				} else if name == "in the package" {
					continue
				}
				maps.Copy(files, c.files)
				p := project(t, nil, files)
				text := "helper"
				if strings.HasPrefix(source, "from pkg import") {
					text = "util.helper"
				}
				id := p.Identity(at(t, p, c.at, "#1", text))
				if got := strings.TrimSuffix(said(id), " assumed"); got != "util.py:1 function" {
					t.Errorf("%s: %q is %s (%s)", name, source, got, id.Reason)
				}
				if got := slices.ContainsFunc(id.Assumed, func(a Assumption) bool { return a.Reason == DirectorySearched }); got != c.assumed {
					t.Errorf("%s: %q with a start %q: assumed %v, want %v", name, source, start, got, c.assumed)
				}
			}
		}
	}
}

// Metadata can expose another root, but only the normal package path
// is known to be searched.
func TestPackagingCandidates(t *testing.T) {
	t.Parallel()
	const metadata, tools, rate = "[project]\nname = \"tax\"\n", "[tool.ruff]\n", "def rate(): pass\n"
	const test, other = "apps/tax/tests/t.py", "apps/shop/tests/t.py"
	const direct, long = "from tax_core.rates import rate\nrate()  #1\n", "from apps.tax.tax_core.rates import rate\nrate()  #1\n"
	const assumed, outside = "rates.py:1 function assumed", "external tax_core.rates.rate"
	const tax, shop = "apps/tax/pyproject.toml", "apps/shop/pyproject.toml"
	const sample = "[tool.example]\ntext=\"\"\"\n[project]\n\"\"\"\n"
	for name, c := range map[string]struct {
		files            map[string]string
		at, source, want string
	}{
		"no manifest":                  {nil, test, direct, outside},
		"a manifest":                   {map[string]string{tax: metadata}, test, direct, assumed},
		"a manifest for tools only":    {map[string]string{tax: tools}, test, direct, outside},
		"unrelated project src":        {map[string]string{"else/src/pyproject.toml": metadata, "else/src/tax_core/__init__.py": "", "else/src/tax_core/rates.py": "\n" + rate}, test, direct, "rates.py:2 function assumed"},
		"an older manifest":            {map[string]string{"apps/tax/setup.cfg": "[options]\n"}, test, direct, assumed},
		"heading as data":              {map[string]string{tax: sample}, test, direct, outside},
		"heading then real table":      {map[string]string{tax: sample + "[build-system] # build\n"}, test, direct, assumed},
		"array of tables":              {map[string]string{tax: "[[project]]\n"}, test, direct, outside},
		"option continuation":          {map[string]string{"apps/tax/setup.cfg": "[flake8]\nexclude=\n  [metadata]\n"}, test, direct, outside},
		"data beside a project":        {map[string]string{tax: sample, shop: metadata, "apps/shop/tax_core/__init__.py": "", "apps/shop/tax_core/rates.py": "\n" + rate}, test, direct, "rates.py:2 function assumed"},
		"a module with the name setup": {map[string]string{"apps/tax/setup.py": rate}, test, direct, outside},
		"inside the package":           {map[string]string{tax: metadata}, "apps/tax/tax_core/use.py", direct, assumed},
		"another project":              {map[string]string{tax: metadata, shop: metadata}, other, direct, assumed},
		"another project, no manifest": {map[string]string{shop: metadata}, other, direct, outside},
		"by the packages around it":    {nil, test, long, "rates.py:1 function"},
		"by those, with metadata":      {map[string]string{tax: metadata}, test, long, "rates.py:1 function"},
		"two projects with the name":   {map[string]string{tax: metadata, shop: metadata, "apps/shop/tax_core/__init__.py": "", "apps/shop/tax_core/rates.py": rate}, test, direct, "unknown"},
		"another without metadata":     {map[string]string{tax: metadata, "apps/shop/tax_core/__init__.py": "", "apps/shop/tax_core/rates.py": rate}, test, direct, assumed},
		"one in the root of the tree":  {map[string]string{tax: metadata, "tax_core/__init__.py": "", "tax_core/rates.py": "\n" + rate}, test, direct, "rates.py:2 function"},
	} {
		files := map[string]string{"apps/tax/tax_core/rates.py": rate, c.at: c.source}
		for _, dir := range []string{"apps", "apps/tax", "apps/tax/tests", "apps/tax/tax_core", "apps/shop", "apps/shop/tests"} {
			files[dir+"/__init__.py"] = ""
		}
		maps.Copy(files, c.files)
		p := project(t, nil, files)
		if id := p.Identity(at(t, p, c.at, "#1", "rate")); said(id) != c.want {
			t.Errorf("%s: got %s (%s), want %s", name, said(id), id.Reason, c.want)
		}
	}
}

// What an answer assumes stays with everything that is built on it.
func TestAssumptionsReachEveryAnswer(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"third_party/kit/__init__.py": "class Kit:\n    def go(self): pass\nSIZE = 3\n",
		"test_it.py": `import kit
class Mine(kit.Kit): pass
def f():
    k = kit.Kit()
    k.go()  #1
    use(kit.SIZE)  #2
    Mine()  #3
    m = Mine()
    m.go()  #4
`,
	}
	check := func(files map[string]string, want bool) {
		p := project(t, nil, files)
		found := func(what string, assumed []Assumption) {
			t.Helper()
			if want != (len(assumed) > 0) || want && assumed[0].Reason != DirectorySearched {
				t.Errorf("%s assumes %v, want %v", what, assumed, want)
			}
		}
		name := func(mark, text string) syntax.Node { return at(t, p, "test_it.py", mark, text) }
		found("the member", p.Identity(name("#1", "k.go")).Assumed)
		found("the type", p.Type(name("#1", "k")).Assumed)
		fns, _, assumed := p.Functions(name("#1", "k.go"))
		if len(fns) != 1 {
			t.Errorf("%d functions", len(fns))
		}
		found("the functions", assumed)
		if _, ok := p.Constant(name("#2", "kit.SIZE")); ok {
			c, _ := p.Constant(name("#2", "kit.SIZE"))
			found("the constant", c.Assumed)
		}
		_, _, assumed = p.Lineage(p.Identity(name("#3", "Mine")).Decl)
		found("the lineage", assumed)
		found("the inherited member", p.Identity(name("#4", "m.go")).Assumed)
	}
	check(files, true)
	files["kit/__init__.py"] = files["third_party/kit/__init__.py"]
	delete(files, "third_party/kit/__init__.py")
	check(files, false)
}

func TestImports(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":           "module ex.com/m\n",
		"b/b.go":           "package b\n",
		"b/more.go":        "package b\n",
		"b/b_test.go":      "package b\n",
		"a.go":             "package m\n\nimport (\n\t\"ex.com/m/b\"\n\t\"fmt\"\n)\n",
		"lost.go":          "package m\n\nimport \"ex.com/m/none\"\n",
		"shop/__init__.py": "",
		"shop/tax.py":      "from . import cart\n",
		"shop/cart.py":     "RATE = 1\n",
		"t.py":             "import os\nfrom shop.cart import RATE\n",
		"dyn.py":           "import importlib\nimportlib.import_module(name)\n",
		"calm.py":          "import importlib\nimportlib.invalidate_caches()\n",
	})
	for name, w := range map[string]struct {
		files    string
		complete bool
	}{
		"a.go": {"b/b.go b/more.go", true}, "lost.go": {"", false}, "b/b.go": {"", true},
		"shop/tax.py": {"shop/__init__.py shop/cart.py", true}, "t.py": {"shop/__init__.py shop/cart.py", true},
		"dyn.py": {"", false}, "calm.py": {"", true}, "none.py": {"", false},
	} {
		if files, complete := p.Imports(name); strings.Join(files, " ") != w.files || complete != w.complete {
			t.Errorf("%s loads %v, complete %v; want %s, %v", name, files, complete, w.files, w.complete)
		}
	}
}

// An import by name comes before every wildcard, whatever that one supplies.
func TestNamedImportBeforeStaticWildcards(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"shop/ATest.java": "package shop;\n\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nimport static com.example.Other.*;\n\nclass ATest {\n  @Test //1\n  void runs() {}\n}\n",
	})
	id := p.Identity(at(t, p, "shop/ATest.java", "//1", "Test"))
	if said(id) != "external org.junit.jupiter.api.Test" || len(id.Assumed) > 0 {
		t.Errorf("got %s (%s), assumed %v", said(id), id.Reason, id.Assumed)
	}
}

func TestVisible(t *testing.T) {
	t.Parallel()
	trees, support := parsed(t, map[string]string{"go.mod": "module ex.com/m\n", "b/b.go": "package b\n", "a.go": "package m\n", "c.py": "x = 1\n"})
	p := New(trees, support, rows{}, nil)
	for surface, want := range map[string]string{"go": "a.go b/b.go", "py": "c.py", "rb": ""} {
		var got []string
		for _, tree := range p.Visible(surface) {
			got = append(got, tree.Path())
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: got %q, want %q", surface, s, want)
		}
	}
}

func TestCompetingImportRoots(t *testing.T) {
	t.Parallel()
	const test = "checks/shop/test_sale.py"
	const source = "from shop.prices import rate\nfrom .prices import rate as local\nrate()  #1\nlocal()  #2\n"
	const known = "prices.py:1 function"
	for _, c := range []struct{ name, rival, want string }{
		{"distant", "apps/other/shop/prices.py", known},
		{"namespace only", "lib/shop/tax.py", known},
		{"beside package", "checks/shop.py", known},
		{"namespace module", "lib/shop/prices.py", known},
		{"namespace subpackage", "shop/prices/__init__.py", known},
		{"package masks child", "lib/shop/__init__.py", "unknown"},
		{"module masks child", "shop.py", "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := project(t, nil, map[string]string{
				test:                      source,
				"checks/shop/__init__.py": "",
				"checks/shop/prices.py":   "def rate(): return 1\n",
				c.rival:                   "\ndef rate(): return 2\n",
			})
			expect(t, p, test, []want{{"#1", "rate", c.want}, {"#2", "local", known}})
		})
	}
}

func TestUncertainImportCandidates(t *testing.T) {
	t.Parallel()
	const test = "apps/shop/tests/test_shop.py"
	const other = "apps/core/lib/prices.py"
	const local = "apps/shop/tests/prices.py"
	const loose = "apps/shop/lib/prices.py"
	const nearby = "apps/shop/lib/prices/__init__.py"
	files := map[string]string{test: "import prices\n", other: ""}
	resolve := func(want ...string) string {
		t.Helper()
		p := project(t, nil, files)
		id := p.query().path(p.files[test], "prices")
		if id.Outcome != Unknown || id.Reason == "" || len(id.Candidates) != len(want) {
			t.Fatalf("want unresolved candidates %v, got %+v", want, id)
		}
		for _, file := range want {
			if !slices.Contains(id.Candidates, p.files[file].root) {
				t.Errorf("missing candidate %s", file)
			}
		}
		return id.Reason
	}
	unproven := resolve(other)
	files[local] = ""
	p := project(t, nil, files)
	if id := p.query().path(p.files[test], "prices"); id.Outcome != Definite || id.Decl != p.files[local].root {
		t.Errorf("distant module displaced the local module: %+v", id)
	}
	files[loose] = ""
	resolve(local, loose)
	files[nearby] = "" // the package wins beside a module
	if resolve(local, nearby) == unproven {
		t.Error("a lone file outside the search roots and competing local files need distinct explanations")
	}
}
