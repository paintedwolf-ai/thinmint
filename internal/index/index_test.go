package index

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type files map[string]string

// with returns the files of a later revision. An empty text removes a file.
func (fs files) with(change files) files {
	out := maps.Clone(fs)
	maps.Copy(out, change)
	maps.DeleteFunc(out, func(_, text string) bool { return text == "" })
	return out
}

// revision indexes files, and takes those that did not change from an earlier
// index.
func revision(t *testing.T, fs files, from *Index, old files) *Index {
	t.Helper()
	tracked := map[string]bool{}
	for name := range fs {
		tracked[name] = true
	}
	x := New(tracked, nil)
	for name, text := range fs {
		if from != nil && old[name] == text {
			if !x.Reuse(from, name) {
				t.Errorf("%s was not there to reuse", name)
			}
			continue
		}
		if err := x.Add(name, []byte(text)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return x
}

const (
	pyTest = "from shop import price\n\ndef test_price():\n    assert price.rate() == 2\n"
	pyRate = "def rate():\n    return 2\n"
	goMod  = "module example.com/shop\n"
	goTest = "package shop\n\nimport \"testing\"\n\nfunc TestRate(t *testing.T) {\n\tif Rate() != 2 {\n\t\tt.Fatal(\"rate\")\n\t}\n}\n"
	goRate = "package shop\n\nfunc Rate() int { return 2 }\n"
	goUses = "package shop\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/price\"\n)\n\nfunc TestRate(t *testing.T) {\n\tif price.Rate() != 2 {\n\t\tt.Fatal(\"rate\")\n\t}\n}\n"
	fixed  = "import pytest\n\n@pytest.fixture\ndef rate():\n    return 2\n"
	asks   = "def test_rate(rate):\n    assert rate == 2\n"
)

// In every case the changed files change the facts of a test in another file.
var dependencies = map[string]struct {
	test    string
	before  files
	change  files
	control files // a change like it that means nothing to the test
}{
	"py imported file": {"tests/test_price.py",
		files{"tests/test_price.py": pyTest, "shop/__init__.py": "x = 1\n", "shop/price.py": pyRate},
		files{"shop/price.py": "def rate():\n    return sum([2])\n"},
		nil},
	"py file behind the imported one": {"tests/test_price.py",
		files{"tests/test_price.py": pyTest, "shop/price.py": "from shop.base import rate\n", "shop/base.py": pyRate, "shop/other.py": pyRate},
		files{"shop/base.py": "def rate():\n    return sum([2])\n"},
		files{"shop/other.py": "def rate():\n    return sum([2])\n"}},
	"py added file": {"tests/test_price.py",
		files{"tests/test_price.py": pyTest, "shop/__init__.py": "x = 1\n"},
		files{"shop/price.py": pyRate},
		files{"shop/prices.py": pyRate}},
	"py removed file": {"tests/test_price.py",
		files{"tests/test_price.py": pyTest, "shop/__init__.py": "x = 1\n", "shop/price.py": pyRate, "shop/prices.py": pyRate},
		files{"shop/price.py": ""},
		files{"shop/prices.py": ""}},
	"py added file that hides another": {"tests/test_price.py",
		files{"tests/test_price.py": "import price\n\ndef test_price():\n    assert price.rate() == 2\n", "price.py": pyRate},
		files{"price/__init__.py": "def rate():\n    return sum([2])\n"},
		files{"prices/__init__.py": "def rate():\n    return sum([2])\n"}},
	"py changed conftest": {"tests/unit/test_rate.py",
		files{"tests/unit/test_rate.py": asks, "tests/conftest.py": fixed, "docs/conftest.py": fixed},
		files{"tests/conftest.py": strings.Replace(fixed, "return 2", "return sum([2])", 1)},
		files{"docs/conftest.py": strings.Replace(fixed, "return 2", "return sum([2])", 1)}},
	"py added conftest": {"tests/unit/test_rate.py",
		files{"tests/unit/test_rate.py": asks},
		files{"tests/conftest.py": fixed},
		files{"docs/conftest.py": fixed}},
	"py removed conftest": {"tests/unit/test_rate.py",
		files{"tests/unit/test_rate.py": asks, "tests/conftest.py": fixed, "docs/conftest.py": fixed},
		files{"tests/conftest.py": ""},
		files{"docs/conftest.py": ""}},
	"py write from a file that nobody imports": {"test_price.py",
		files{"test_price.py": "from cost import RATE\n\ndef test_price():\n    assert price() == RATE\n", "cost.py": "RATE = 2\n", "patch.py": "import cost\n", "tax.py": "RATE = 2\n"},
		files{"patch.py": "import cost\n\ncost.RATE = 3\n"},
		files{"patch.py": "import tax\n\ntax.RATE = 3\n"}},
	"py imported constant": {"test_price.py",
		files{"test_price.py": "from cost import RATE\n\ndef test_price():\n    assert price() == RATE\n", "cost.py": "RATE = 2\nTAX = 5\n"},
		files{"cost.py": "RATE = 3\nTAX = 5\n"},
		files{"cost.py": "RATE = 2\nTAX = 6\n"}},
	"py lines above a helper": {"tests/test_price.py",
		files{"tests/test_price.py": pyTest, "shop/price.py": pyRate},
		files{"shop/price.py": "def rate():\n    return sum([2])\n"},
		files{"shop/price.py": "# The rate.\n\n\n" + pyRate}},
	"go lines above a helper": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goTest, "rate.go": goRate},
		files{"rate.go": "package shop\n\nfunc Rate() int { return other() }\n"},
		files{"rate.go": "package shop\n\n// Rate is the rate.\nfunc Rate() int { return 2 }\n"}},
	"go file of the package": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goTest, "rate.go": goRate, "other/rate.go": "package other\n\nfunc Rate() int { return 2 }\n"},
		files{"rate.go": "package shop\n\nfunc Rate() int { return other() }\n"},
		files{"other/rate.go": "package other\n\nfunc Rate() int { return other() }\n"}},
	"go added file of the package": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goTest},
		files{"rate.go": goRate},
		files{"other/rate.go": goRate}},
	"go removed file of the package": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goTest, "rate.go": goRate, "other/rate.go": goRate},
		files{"rate.go": ""},
		files{"other/rate.go": ""}},
	"go imported package": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goUses, "price/rate.go": "package price\n\nfunc Rate() int { return 2 }\n"},
		files{"price/rate.go": "package price\n\nfunc Rate() int { return other() }\n"},
		nil},
	"go changed manifest": {"rate_test.go",
		files{"go.mod": goMod, "rate_test.go": goUses, "price/rate.go": "package price\n\nfunc Rate() int { return 2 }\n"},
		files{"go.mod": "module example.com/store\n"},
		nil},
	"go added manifest": {"rate_test.go",
		files{"rate_test.go": goUses, "price/rate.go": "package price\n\nfunc Rate() int { return 2 }\n"},
		files{"go.mod": goMod},
		nil},
}

func facts(t *testing.T, x *Index, name string) []*graph.Test {
	t.Helper()
	lowered, readErr := x.Open().Tests(name, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return lowered
}

func TestFactsFollowOtherFiles(t *testing.T) {
	for name, c := range dependencies {
		t.Run(name, func(t *testing.T) {
			try := func(change files, matters bool) {
				t.Helper()
				after := c.before.with(change)
				old := revision(t, c.before, nil, nil)
				reused, fresh := revision(t, after, old, c.before), revision(t, after, nil, nil)
				was, is := facts(t, old, c.test), facts(t, fresh, c.test)
				if len(was) != 1 || len(is) != 1 {
					t.Fatalf("%d tests before and %d after", len(was), len(is))
				}
				if differs := !graph.SameFacts(was[0], is[0]); differs != matters {
					t.Errorf("the facts differ: %v", differs)
				}
				if got := facts(t, reused, c.test); len(got) != 1 || !graph.SameFacts(got[0], is[0]) {
					t.Error("reused files give other facts than new ones")
				}
			}
			try(c.change, true)
			if c.control != nil {
				try(c.control, false)
			}
		})
	}
}

func TestAdd(t *testing.T) {
	x := New(map[string]bool{"a.py": true, "b.py": true}, nil)
	if err := x.Add("a.py", make([]byte, maxFile+1)); err == nil {
		t.Error("a file over the limit was read")
	}
	if err := x.Add("b.py", []byte("def f(:\n")); err != nil || x.Losses("b.py") == 0 || x.Losses("a.py") > 0 {
		t.Errorf("parse errors: %v, %v and %v", err, x.Losses("b.py") > 0, x.Losses("a.py") > 0)
	}
	if x.Reuse(x, "b.py") || x.Reuse(nil, "b.py") || New(nil, nil).Reuse(x, "a.py") {
		t.Error("a file was reused that is not there")
	}
}

// A Lowerer answers from the files that were there when it was made.
func TestWhatIsOpenMayBeInAnotherFile(t *testing.T) {
	const own = "class Rate(Shared):\n    def test_rate(self):\n        self.check(2)\n"
	base := strings.Repeat("# what every test shares\n", 40) + "from outside import Base\n\nclass Shared(Base):\n    x = 1\n"
	for name, c := range map[string]struct {
		files files
		want  string
	}{
		"base of a base": {files{"rate.py": "from shared import Shared\n\n" + own, "shared.py": base}, "of shared.py: "},
		"base":           {files{"rate.py": "from outside import Shared\n\n" + own}, "line 3: "},
	} {
		t.Run(name, func(t *testing.T) {
			got := revision(t, c.files, nil, nil).Open().Code("rate.py", true) // no runner reads it for its name
			if got.Known || !strings.Contains(got.Why, c.want) {
				t.Errorf("%+v, want it open for a reason %q", got, c.want)
			}
		})
	}
}

func TestRevisionKeepsItsFiles(t *testing.T) {
	c := dependencies["py imported file"]
	x := revision(t, c.before, nil, nil)
	first := x.Open().Tests
	before, err := first(c.test, graph.FileLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Add("shop/price.py", []byte(c.change["shop/price.py"])); err != nil {
		t.Fatal(err)
	}
	after, err := first(c.test, graph.FileLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !graph.SameFacts(after[0], before[0]) {
		t.Error("a file that was added later changed an answer")
	}
	if graph.SameFacts(facts(t, x, c.test)[0], before[0]) {
		t.Error("a new Lowerer does not see the file")
	}
}

func TestAddParsesSourceWhenAlsoSupport(t *testing.T) {
	// conftest.py is a supported Python source file; if a runner also treats a
	// source-language file as config/support, Add must keep both roles.
	x := New(map[string]bool{"conftest.py": true}, nil)
	if err := x.Add("conftest.py", []byte("def helper():\n    return 1\n")); err != nil {
		t.Fatal(err)
	}
	if x.trees["conftest.py"] == nil {
		t.Error("conftest.py was not parsed into source trees")
	}
}

func TestMixedAndUnresolvedTestDiscovery(t *testing.T) {
	t.Run("recognized test beside unresolved registration", func(t *testing.T) {
		src := "from outside import Base\n\ndef test_ok():\n    assert 1 == 1\n\nclass Extra(Base):\n    def test_extra(self):\n        self.check(1)\n"
		rev := revision(t, files{"test_mixed.py": src}, nil, nil).Open()
		code := rev.Code("test_mixed.py", true)
		if !code.Tests || code.Known || code.Why == "" {
			t.Errorf("Code(test_mixed.py) = %+v, want Tests=true Known=false with non-empty Why", code)
		}
		tests, readErr := rev.Tests("test_mixed.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) == 0 {
			t.Error("Tests(test_mixed.py) dropped recognized test_ok")
		}
	})
	t.Run("unresolved only in conventionally named test file", func(t *testing.T) {
		src := "from outside import Base\n\nclass Extra(Base):\n    def test_extra(self):\n        self.check(1)\n"
		rev := revision(t, files{"test_only_open.py": src}, nil, nil).Open()
		code := rev.Code("test_only_open.py", true)
		if code.Known || code.Why == "" {
			t.Errorf("Code(test_only_open.py) = %+v, want Known=false with non-empty Why", code)
		}
	})
}

func TestDiscoveryOutsideSelection(t *testing.T) {
	const helper = "helper_test.go"
	r := revision(t, files{
		"go.mod": goMod,
		"shop_test.go": `package shop
import "testing"
func TestShop(t *testing.T) { check(t) }
`,
		helper: `package shop
import "testing"
func check(t *testing.T) {
 t.Run("rate", func(t *testing.T) { if Rate() != 2 { t.Fatal() } })
}
func TestOther(t *testing.T) {}
`,
		"rate.go":     goRate,
		"discount.py": "import unittest\nclass Price(unittest.TestCase):\n    def test_cost(self):\n        self.assertEqual(cost(), 2)\n",
	}, nil, nil).Open()
	if c := r.Code(helper, false); !c.Tests || c.Known || c.Why == "" {
		t.Fatalf("expected test code with discovery still open, got %+v", c)
	}
	if c := r.Code("rate.go", false); c.Tests || !c.Known {
		t.Errorf("production code: %+v", c)
	}
	if c := r.Code("discount.py", false); !c.Tests || c.Discovered != 1 {
		t.Errorf("test declared in ordinary source: %+v", c)
	}
	tests, readErr := r.Tests("shop_test.go", graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 2 || tests[1].Path != helper || len(tests[1].Checks) != 1 {
		t.Fatalf("expected one checked subtest in the helper, got %+v", tests)
	}
	if c := r.Code(helper, true); !c.Tests || !c.Known || c.Discovered != 1 {
		t.Errorf("explicit discovery should find the independent test, got %+v", c)
	}
	if failed := r.Failed(); len(failed) > 0 {
		t.Fatal(failed)
	}
}

func TestDescriptorChoiceKeepsProductionGuardsOutOfTestChecks(t *testing.T) {
	const product = `from choice import view
class Item:
    @view
    def price(self): return 1

def total(n):
    if n < 0: raise ValueError()
    return n + 1
`
	const choice = `from typing import TYPE_CHECKING
if TYPE_CHECKING:
    view = property
else:
    from functools import cached_property as view
`
	for _, tc := range []struct {
		name, check string
	}{
		{"assertion", "assert total(2) == 3"},
		{"guard", "if total(2) != 3: raise AssertionError()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := revision(t, files{
				"choice.py":    choice,
				"stock.py":     product,
				"test_sale.py": "from stock import total\ndef test_price():\n    " + tc.check + "\n",
			}, nil, nil).Open()
			if c := r.Code("stock.py", true); !c.Known || c.Tests {
				t.Fatalf("production discovery: %+v", c)
			}
			tests, readErr := r.Tests("test_sale.py", graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Checks) != 1 || tests[0].Checks[0].Path != "test_sale.py" {
				t.Fatalf("expected just the test's check, got %+v", tests)
			}
			if !slices.ContainsFunc(tests[0].Operations, func(op *graph.Operation) bool {
				return op.Production && op.Summary != nil && op.Summary.Path == "stock.py"
			}) {
				t.Error("the call to total was not classified as production")
			}
		})
	}
}

func TestDiscoveryCountsDeclarationsBeforeLocalCalls(t *testing.T) {
	const name = "shop_test.go"
	const body = `package shop
import "testing"
func TestShop(t *testing.T) {
	check := func() {
		t.Run("sale", func(t *testing.T) {
			t.Run("rate", func(t *testing.T) { if Rate() != 2 { t.Error() } })
		})
	}
	_ = check
`
	for _, tc := range []struct {
		run  string
		want []string
	}{
		{"", []string{"TestShop"}},
		{"check()", []string{"TestShop", "TestShop/sale", "TestShop/sale/rate"}},
	} {
		r := revision(t, files{"go.mod": goMod, "rate.go": goRate, name: body + tc.run + "\n}"}, nil, nil).Open()
		if c := r.Code(name, true); !c.Tests || !c.Known || c.Discovered != 1 {
			t.Errorf("declared tests for %q: %+v", tc.run, c)
		}
		var got []string
		lowered, readErr := r.Tests(name, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, test := range lowered {
			got = append(got, test.Name)
		}
		if len(r.Failed()) > 0 || !slices.Equal(got, tc.want) {
			t.Errorf("activated tests for %q: got %v, want %v, failures %v", tc.run, got, tc.want, r.Failed())
		}
	}
}

func TestConfiguredHelperRole(t *testing.T) {
	const helper = "test_support.py"
	const client = "test_client.py"
	for _, tc := range []struct {
		name, patterns, extra string
		production, uncertain bool
	}{
		{"test file", "test_*.py", "", false, false},
		{"production file", "test_client.py", "", true, false},
		{"possible helper", "test_client.py [ab].py", "", false, true},
		{"has a registration", "test_client.py [ab].py", "\ndef test_probe():\n    assert label() == 'blue'\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := revision(t, files{
				"pytest.ini": "[pytest]\npython_files = " + tc.patterns + "\n",
				helper:       "def label():\n    return 'blue'\n" + tc.extra,
				client:       "from test_support import label\ndef test_color():\n    assert label() == 'blue'\n",
			}, nil, nil).Open()
			if c := r.Code(helper, true); !c.Known || c.Why != "" || (c.Discovered > 0) != (tc.extra != "") {
				t.Fatalf("helper discovery: %+v", c)
			}
			tests, readErr := r.Tests(client, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("expected the caller's assertion: %+v", tests)
			}
			if !slices.ContainsFunc(tests[0].Operations, func(op *graph.Operation) bool {
				return op.Summary != nil && op.Summary.Path == helper && op.Production == tc.production && op.MayBeProduction == tc.uncertain
			}) {
				t.Errorf("expected production %t, uncertain %t for call into %s", tc.production, tc.uncertain, helper)
			}
		})
	}
}

// TestNilFrameworksIgnoresPlantedWorkingTreeFiles verifies that index entry
// points given a nil *frameworks.Set use only built-in tables and ignore
// convention files planted in the working tree, while explicitly passing the
// same file via frameworks.Extended activates it.
func TestNilFrameworksIgnoresPlantedWorkingTreeFiles(t *testing.T) {
	const plantedTable = "framework: soup\nsurfaces: [go]\nsettings:\n- {file: soup.toml, sections: [soup]}\nbind: [{import: example.com/soup}]\nnames:\n  It: {registers: test, by: call, title: [{argument: 0}], body: [{argument: 1}]}\n"
	dir := t.TempDir()
	plantedHidden := filepath.Join(dir, ".thinmint", "frameworks.yaml")
	plantedRoot := filepath.Join(dir, "frameworks.yaml")
	if err := os.MkdirAll(filepath.Dir(plantedHidden), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{plantedHidden, plantedRoot} {
		if err := os.WriteFile(p, []byte(plantedTable), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)

	explicitSet, err := frameworks.Extended(plantedHidden)
	if err != nil {
		t.Fatalf("frameworks.Extended(planted) failed: %v", err)
	}

	// Reads(path, nil) must ignore planted tables; explicit set recognizes soup.toml.
	if Reads("soup.toml", nil) {
		t.Fatal("Reads(\"soup.toml\", nil) unexpectedly used planted framework table")
	}
	if !Reads("soup.toml", explicitSet) {
		t.Fatal("Reads(\"soup.toml\", explicitSet) did not recognize configured file")
	}

	// New and NewWithStorage with nil set must ignore planted tables when lowering.
	const src = "package shop\n\nimport \"example.com/soup\"\n\nfunc init() {\n\tsoup.It(\"custom\", func() {})\n}\n"
	tracked := map[string]bool{"shop_test.go": true}

	for name, idx := range map[string]*Index{
		"New":            New(tracked, nil),
		"NewWithStorage": NewWithStorage(tracked, nil, syntax.NewStorage(syntax.StorageLimit)),
	} {
		if err := idx.Add("shop_test.go", []byte(src)); err != nil {
			t.Fatalf("%s.Add: %v", name, err)
		}
		tests, err := idx.Open().Tests("shop_test.go", graph.FileLimit)
		if err != nil {
			t.Fatalf("%s.Tests: %v", name, err)
		}
		if len(tests) != 0 {
			t.Fatalf("%s with nil frameworks unexpectedly discovered %d test(s) from planted table", name, len(tests))
		}
	}

	explicitIdx := NewWithStorage(tracked, explicitSet, syntax.NewStorage(syntax.StorageLimit))
	if err := explicitIdx.Add("shop_test.go", []byte(src)); err != nil {
		t.Fatalf("explicitIdx.Add: %v", err)
	}
	explicitTests, err := explicitIdx.Open().Tests("shop_test.go", graph.FileLimit)
	if err != nil {
		t.Fatalf("explicitIdx.Tests: %v", err)
	}
	if len(explicitTests) != 1 || explicitTests[0].Name != "custom" {
		t.Fatalf("explicit frameworks discovered %+v, want 1 test named \"custom\"", explicitTests)
	}
}
