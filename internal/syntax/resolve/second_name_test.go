package resolve

import (
	"maps"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A package can give a function that it imports a second and a third name, one
// of which is its own name. A call of any of them runs the function.
func TestSecondNameOfAnImportedFunction(t *testing.T) {
	t.Parallel()
	const uses = "import attr\nattr.ib()  #1\nattr.attrib()  #2\nattr.s()  #3\nattr.attrs()  #4\n"
	for name, c := range map[string]map[string]string{
		"two names":               {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attrs\nib = attrib\n"},
		"in a chain":              {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attributes = attrs\nib = other = attrib\n"},
		"the name of the module":  {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attributes = attrs\nib = attr = attrib\n"},
		"names that are computed": {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attrs\nib = attrib\ndef __getattr__(name): return name\n"},
		"names that are listed":   {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attrs\nib = attrib\ndef __dir__(): return sorted(set(globals()))\n"},
		"names written elsewhere": {"src/attr/__init__.py": "import sys\nfrom ._make import attrib, attrs\ns = attrs\nib = attrib\ndef load(mod_name, name, mod):\n    sys.modules[mod_name].__dict__[name] = mod\n"},
		"an unknown object":       {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attrs\nib = attrib\n", "tests/test_b.py": "def test_b(any):\n    setattr(any, 'x', 1)\n    setattr(any, any.name, 1)\n"},
		"functions with a table":  {"src/attr/__init__.py": "from ._make import attrib, attrs\ns = attrs\nib = attrib\n", "src/attr/_make.py": "def attrib(): pass\ndef attrs(): pass\ndef fill(cls, sys):\n    globs = {}\n    globs.update(sys.modules[cls.__module__].__dict__)\n    setattr(cls, 'x', 1)\n"},
	} {
		files := map[string]string{
			"pyproject.toml":    "[project]\nname = \"attrs\"\n",
			"src/attr/_make.py": "def attrib(): pass\ndef attrs(): pass\n",
			"tests/__init__.py": "",
			"tests/test_a.py":   uses,
		}
		maps.Copy(files, c)
		p := project(t, nil, files)
		for mark, text := range map[string]string{"#1": "attr.ib", "#2": "attr.attrib", "#3": "attr.s", "#4": "attr.attrs"} {
			n := at(t, p, "tests/test_a.py", mark, text)
			id := p.Identity(n)
			fns, complete, assumed := p.Functions(n)
			if id.Outcome != Definite || id.Decl.Kind() != syntax.Function || !complete || len(fns) != 1 {
				t.Errorf("%s: %s is %s (%s), %d functions, complete %v, assumed %v", name, text, said(id), id.Reason, len(fns), complete, assumed)
			}
		}
	}
}
