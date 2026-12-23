package index

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

type files map[string]string

// with returns the files of a later revision. An empty text removes a file.
func (fs files) with(change files) files {
	out := maps.Clone(fs)
	maps.Copy(out, change)
	maps.DeleteFunc(out, func(_, text string) bool { return text == "" })
	return out
}

// unreadable is the text of a file that is tracked and not added.
const unreadable = "?"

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
		if text == unreadable {
			continue
		}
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
	"py file behind conftest": {"tests/test_rate.py",
		files{"tests/test_rate.py": asks, "tests/conftest.py": "from tests.shared import rate\n", "tests/shared.py": fixed},
		files{"tests/shared.py": strings.Replace(fixed, "return 2", "return sum([2])", 1)},
		nil},
	"py write from outside": {"test_price.py",
		files{"test_price.py": "import price\n\ndef test_price():\n    assert price.rate == 2\n", "price.py": "rate = 2\n", "patch.py": "import price\n", "cost.py": "rate = 2\n"},
		files{"patch.py": "import price\n\nprice.rate = 3\n"},
		files{"cost.py": "rate = 3\n"}},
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

func facts(x *Index, name string) []*graph.Test { return x.Lowerer()(name) }

func TestAffectedCoversEveryDependency(t *testing.T) {
	for name, c := range dependencies {
		t.Run(name, func(t *testing.T) {
			try := func(change files, matters bool) {
				t.Helper()
				after := c.before.with(change)
				changed := map[string]bool{}
				for name := range change {
					changed[name] = true
				}
				old := revision(t, c.before, nil, nil)
				reused, fresh := revision(t, after, old, c.before), revision(t, after, nil, nil)
				was, is := facts(old, c.test), facts(fresh, c.test)
				if len(was) != 1 || len(is) != 1 {
					t.Fatalf("%d tests before and %d after", len(was), len(is))
				}
				if differs := !reflect.DeepEqual(was, is); differs != matters {
					t.Errorf("the facts differ: %v", differs)
				}
				if got := facts(reused, c.test); !reflect.DeepEqual(got, is) {
					t.Error("reused files give other facts than new ones")
				}
				if got := old.Affected(changed)[c.test] || reused.Affected(changed)[c.test]; got != matters {
					t.Errorf("affected: %v", got)
				}
			}
			try(c.change, true)
			if c.control != nil {
				try(c.control, false)
			}
		})
	}
}

// What a file says that was never read is not known, so any change can matter
// to whoever depends on it.
func TestUnreadFileDependsOnEverything(t *testing.T) {
	fs := files{"test_price.py": pyTest, "shop/price.py": unreadable, "far/away.py": "x = 1\n"}
	changed := map[string]bool{"far/away.py": true}
	if !revision(t, fs, nil, nil).Affected(changed)["test_price.py"] {
		t.Error("the test does not depend on what the unread file may import")
	}
	fs["shop/price.py"] = pyRate
	if revision(t, fs, nil, nil).Affected(changed)["test_price.py"] {
		t.Error("the test depends on a file that nothing names")
	}
}

// A change can travel through a file that writes into another one.
func TestAffectedThroughAWriter(t *testing.T) {
	x := revision(t, files{
		"test_price.py": "import price\n", "price.py": "x = 1\n", "consts.py": "K = 3\n",
		"patch.py": "import price\nimport consts\n\nprice.rate = consts.K\n",
	}, nil, nil)
	if !x.Affected(map[string]bool{"consts.py": true})["test_price.py"] {
		t.Error("the value that patch.py gives price.rate is not followed")
	}
}

func TestNothingChanged(t *testing.T) {
	x := revision(t, dependencies["py imported file"].before, nil, nil)
	if got := x.Affected(map[string]bool{"shop/price.py": false}); len(got) != 0 {
		t.Errorf("affected: %v", got)
	}
}

func TestDirectDeps(t *testing.T) {
	x := revision(t, files{
		"tests/unit/test_price.py": pyTest, "tests/conftest.py": fixed, "docs/conftest.py": fixed,
		"shop/price.py": "from shop.base import rate\n", "shop/base.py": pyRate,
	}, nil, nil)
	want := []string{"shop/price.py", "tests/conftest.py"}
	if got := x.DirectDeps("tests/unit/test_price.py"); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := x.DirectDeps("missing.py"); got != nil {
		t.Errorf("a file that is not there depends on %v", got)
	}
}

func TestAdd(t *testing.T) {
	x := New(map[string]bool{"a.py": true, "b.py": true}, nil)
	if err := x.Add("a.py", make([]byte, maxFile+1)); err == nil {
		t.Error("a file over the limit was read")
	}
	if err := x.Add("b.py", []byte("def f(:\n")); err != nil || !x.HasParseError("b.py") || x.HasParseError("a.py") {
		t.Errorf("parse errors: %v, %v and %v", err, x.HasParseError("b.py"), x.HasParseError("a.py"))
	}
	if x.Reuse(x, "b.py") || x.Reuse(nil, "b.py") || New(nil, nil).Reuse(x, "a.py") {
		t.Error("a file was reused that is not there")
	}
}

// A Lowerer answers from the files that were there when it was made.
func TestLowererKeepsItsFiles(t *testing.T) {
	c := dependencies["py imported file"]
	x := revision(t, c.before, nil, nil)
	first := x.Lowerer()
	before := first(c.test)
	if err := x.Add("shop/price.py", []byte(c.change["shop/price.py"])); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first(c.test), before) {
		t.Error("a file that was added later changed an answer")
	}
	if reflect.DeepEqual(facts(x, c.test), before) {
		t.Error("a new Lowerer does not see the file")
	}
}
