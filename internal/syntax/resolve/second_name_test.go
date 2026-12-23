package resolve

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A package gives a function that it imports further names, one of which is its
// own, and tells its names. A call of any of them runs that function alone, for
// as long as the map of the names is only listed.
func TestFurtherNamesOfAFunctionWhereTheNamesAreRead(t *testing.T) {
	t.Parallel()
	for reads, complete := range map[string]bool{
		"":                                true,
		"sorted(set(globals()))":          true,
		"[name for name in list(vars())]": true,
		"len(globals())":                  true,
		"__import__('lib', globals())":    true,
		"fill(globals())":                 false,
		"dict(globals())":                 true,
		"sorted(names, key=globals())":    false,
		"list(globals().values())":        true,
		"own(globals())":                  false,
	} {
		source := "from lib import fill, names\nfrom ._make import attrib, attrs\ns = attributes = attrs\nib = attr = attrib\ndef own(given): given['ib'] = 1\n"
		if reads != "" {
			source += "def __dir__(): return " + reads + "\n"
		}
		p := project(t, nil, map[string]string{
			"pyproject.toml":       "[project]\nname = \"attrs\"\n",
			"src/attr/__init__.py": source,
			"src/attr/_make.py":    "def attrib(): pass\ndef attrs(): pass\n",
			"tests/test_a.py":      "import attr\nattr.ib()  #1\nattr.attrib()  #2\nattr.s()  #3\nattr.attr()  #4\n",
		})
		for mark, text := range map[string]string{"#1": "attr.ib", "#2": "attr.attrib", "#3": "attr.s", "#4": "attr.attr"} {
			n := at(t, p, "tests/test_a.py", mark, text)
			fns, all, _ := p.Functions(n)
			if id := p.Identity(n); id.Outcome != Definite || id.Decl.Kind() != syntax.Function || len(fns) != 1 || all != complete {
				t.Errorf("%q: %s is %s (%s) with %d functions, complete %v", reads, text, said(id), id.Reason, len(fns), all)
			}
		}
	}
	// A list can change through a copy of the names, and not through a list of them.
	for use, fixed := range map[string]bool{"dict(globals())['SIZES'].append(3)": false, "sorted(globals())": true} {
		p := project(t, nil, map[string]string{"shop.py": "SIZES = [1, 2]\n" + use + "\n", "test_a.py": "import shop\nuse = shop.SIZES  #1\n"})
		if _, ok := p.Constant(at(t, p, "test_a.py", "#1", "shop.SIZES")); ok != fixed {
			t.Errorf("after %s: the list is fixed %v, want %v", use, ok, fixed)
		}
	}
	// A function of the project with the name of one that lists.
	p := project(t, nil, map[string]string{
		"shop.py":   "def set(given): given['tax'] = 1\ndef tax(): pass\nset(globals())\n",
		"test_a.py": "import shop\nshop.tax()  #1\n",
	})
	if _, all, _ := p.Functions(at(t, p, "test_a.py", "#1", "shop.tax")); all {
		t.Error("the name can be set by a function that is named set")
	}
}
