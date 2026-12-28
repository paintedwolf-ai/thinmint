package lifecycle

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A discovery walk needs one ordered family. Each sibling contributes
// declarations without retaining a second directory of its own.
func TestDirectoryFamily(t *testing.T) {
	const head = "package shop\nimport \"testing\"\n"
	files := map[string]string{
		"shop/main_test.go": head + "func TestMain(m *testing.M){ m.Run() }\n",
	}
	for i := range 24 {
		files[fmt.Sprintf("shop/a%02d_test.go", i)] = head + fmt.Sprintf("func TestRow%d(t *testing.T){}\n", i)
	}
	scan, trees := scanOf(t, frameworks.Builtin(), files)
	e := &engine{reader: scan.newReader(scan.program), scan: scan, scopes: map[syntax.Node]*scope{}}
	e.project = newProject(scan, e.constantText)
	for i, tree := range trees[:2] {
		var got []*syntax.Tree
		for _, member := range e.file(tree).family() {
			got = append(got, member.node.Tree())
		}
		want := slices.Concat(trees[:i], trees[i+1:], trees[i:i+1])
		if !slices.Equal(got, want) {
			t.Fatalf("%s: siblings must precede the file in directory order", tree.Path())
		}
		links := 0
		for _, s := range e.scopes {
			links += len(s.lineage)
		}
		if links > (i+1)*len(trees) {
			t.Errorf("%d directory entries retained after %d requests for %d files", links, i+1, len(trees))
		}
		tests, open, err := scan.Discover(tree)
		if err != nil || len(open) != 0 || len(tests) != 1 {
			t.Fatalf("%s: %v, %d open, %v", tree.Path(), summary(tests), len(open), err)
		}
		test := tests[0]
		if len(test.Before) != 1 || len(test.After) != 1 || !test.Before[0].Around.Valid() || test.Before[0].Around != test.After[0].Around || test.Before[0].Body.Tree().Path() != "shop/main_test.go" {
			t.Fatalf("%s: missing or duplicated TestMain", tree.Path())
		}
	}
}

func TestProviderOrderAcrossCyclicImports(t *testing.T) {
	const fixture = "import pytest\n@pytest.fixture\n"
	for _, tc := range []struct{ imports, want string }{
		{"from left import total\n", "conftest.py"},
		{"from left import total\nfrom right import cost\n", "right.py"},
	} {
		files := map[string]string{
			"left.py":      fixture + "def total(cost): return cost+1\nfrom right import cost\n",
			"right.py":     fixture + "def cost(): return 5\nfrom left import total\n",
			"conftest.py":  fixture + "def cost(): return 2\n",
			"test_item.py": tc.imports + "def test_amount(total): assert total>0\n",
		}
		tests, open, err := discoverIn(t, frameworks.Builtin(), "test_item.py", files)
		if err != nil || len(open) != 0 || len(tests) != 1 || len(tests[0].Inputs) != 1 {
			t.Fatalf("%s: %q, %d open, %v", tc.imports, summary(tests), len(open), err)
		}
		in := tests[0].Inputs[0]
		if !in.Provider.Valid() || in.Provider.Tree().Path() != "left.py" || len(in.Inputs) != 1 || !in.Inputs[0].Provider.Valid() || in.Inputs[0].Provider.Tree().Path() != tc.want {
			t.Errorf("%s: expected total to use cost from %s, got %+v, gaps %q", tc.imports, tc.want, in, gaps(tests[0]))
		}
	}
}

func TestFinalMembers(t *testing.T) {
	const first = "def test_price(): assert True\n"
	const second = "def test_price(): assert False\n"
	for name, c := range map[string]struct{ source, want string }{
		"replacement":                    {first + second, "never runs"},
		"conditional":                    {first + "if enabled():\n    " + second, "unknown when"},
		"alternatives":                   {"if enabled():\n    " + first + "else:\n    " + second, "when when"},
		"deleted":                        {first + "del test_price\n", "never"},
		"bare decorated":                 {"import pytest\n@pytest.mark.parametrize('x',[1])\ndef test_price(x): assert x == 1\ntest_price: object\n", "runs"},
		"bare class":                     {"class TestRates:\n    def test_price(self): pass\nTestRates: type\n", "runs"},
		"bare method":                    {"class TestRates:\n    def test_price(self): pass\n    test_price: object\n", "runs"},
		"saved early":                    {first + "test_copy = test_price\n" + second, "unknown runs"},
		"saved late":                     {first + second + "test_copy = test_price\n", "never runs"},
		"wrapped":                        {first + "test_copy = wrap(test_price)\n" + second, "unknown runs"},
		"nested":                         {"class TestRates:\n    def test_price(self): pass\nclass TestGroup:\n    class TestStore(TestRates): pass\ndel TestRates\n", "unknown"},
		"class read":                     {first + "class TestStore:\n    test_copy = test_price\n" + second, "unknown runs"},
		"class local":                    {first + "class TestStore:\n    test_price = None\n    test_copy = test_price\n" + second, "never runs"},
		"deferred":                       {first + "def unused(): return test_price\n" + second, "never runs"},
		"default":                        {first + "def saved(value=test_price): pass\n" + second, "unknown runs"},
		"called":                         {first + "value = test_price()\n" + second, "never runs"},
		"extended":                       {"class TestRates:\n    def test_price(self): pass\nclass TestRates(TestRates): pass\n", "unknown"},
		"bare annotation":                {first + "test_price: object\n", "runs"},
		"restored":                       {first + "saved = test_price\n" + second + "test_price = saved\n", "unknown unknown"},
		"assignment":                     {first + "test_price = test_price\n", "unknown"},
		"wildcard":                       {first + second + "from elsewhere import *\n", "unknown unknown"},
		"decorated first":                {"@wrap\n" + first + second, "unknown runs"},
		"decorated literal":              {"@wrap\n" + first + "test_price = None\n", "unknown"},
		"decorated class":                {"@wrap\nclass TestRates:\n    def test_price(self): pass\ndel TestRates\n", "unknown"},
		"decorated member":               {"class TestRates:\n    @wrap\n    def test_price(self): pass\n    def test_price(self): pass\n", "unknown runs"},
		"published before class removal": {"class TestRates:\n    @wrap\n    def test_price(self): pass\ndel TestRates\n", "unknown"},
		"decorated":                      {first + "@replace\n" + second, "unknown unknown"},
		"unittest":                       {"import unittest\nclass Cart(unittest.TestCase):\n    def test_price(self): pass\n    def test_price(self): pass\n", "never runs"},
		"other owner":                    {"class TestOne:\n    def test_price(self): pass\nclass TestTwo:\n    def test_price(self): pass\n", "runs runs"},
	} {
		t.Run(name, func(t *testing.T) {
			scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{"test_prices.py": c.source})
			tests, _, err := scan.Discover(trees[0])
			var got []string
			for _, test := range tests {
				got = append(got, state(test.Runs))
			}
			if err != nil || strings.Join(got, " ") != c.want {
				t.Fatalf("states %v, want %s, err %v", got, c.want, err)
			}
		})
	}
}

func TestClassMemberOrderAndOwnership(t *testing.T) {
	scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{
		"test_cart.py": `class Base:
    def second(self): pass
    def first(self): pass
class TestCart(Base):
    def test_total(self): self.first()
class Empty:
    pass
`,
	})
	tree := trees[0]
	e := &engine{reader: scan.newReader(scan.forFile(tree)), scan: scan, scopes: map[syntax.Node]*scope{}}
	e.project = newProject(scan, e.constantText)
	top := e.file(tree)
	items := tree.Root().All(syntax.PartItems)
	if tree.HasLoss() || len(items) != 3 {
		t.Fatal("expected three classes")
	}
	base := items[0].All(syntax.PartMembers)
	pending := &scope{kind: inClass, node: items[0]}
	if len(base) != 2 || !slices.Equal(e.members(pending), base) || pending.members != nil {
		t.Fatal("an early lookup should read both methods without declaring the class")
	}
	child := e.class(items[1], top)
	parent := e.class(items[0], top)
	own := items[1].All(syntax.PartMembers)
	if len(own) != 1 || !e.ofClass(base[1], child) || e.ofClass(own[0], parent) {
		t.Fatal("only the child should see both classes' methods")
	}
	for _, tc := range []struct {
		s    *scope
		want []syntax.Node
	}{{child, own}, {parent, base}, {e.class(items[2], top), nil}} {
		got := e.members(tc.s)
		if got == nil || !slices.Equal(got, tc.want) || !slices.Equal(tc.s.members, tc.want) {
			t.Fatalf("%s: declaration order or ownership changed", tc.s.name)
		}
		if len(got) > 0 && &got[0] != &tc.s.members[0] {
			t.Fatal("reassembled members on lookup")
		}
	}
}

func TestSuiteHelperInAnotherFile(t *testing.T) {
	for _, tc := range []struct{ call, want string }{
		{"s.help()", "TestShop runs, TestA runs, TestA>nested runs"},
		{"new(Till).help()", "TestShop runs, TestA runs"},
	} {
		tests := read(t, map[string]string{
			"go.mod": "module example.com/shop\n",
			"helper_test.go": `package shop
func (s *Shop) help() { s.Run("nested", func() {}) }
func (t *Till) help() { t.Run("other", func() {}) }
`,
			"shop_test.go": `package shop
import (
	"testing"
	"github.com/stretchr/testify/suite"
)
type Shop struct{ suite.Suite }
type Till struct{ suite.Suite }
func TestShop(t *testing.T) { suite.Run(t, new(Shop)) }
func (s *Shop) TestA() { ` + tc.call + ` }
`,
		})
		if got := under(tests); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.call, got, tc.want)
		}
	}
}
