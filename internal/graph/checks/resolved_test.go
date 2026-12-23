package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestPlaceOfAScannedLibrary reads a library whose own source is scanned. If only
// its place in the tree suggests the full name, the double relies on that. A script
// that installs the root settles where imports start.
func TestPlaceOfAScannedLibrary(t *testing.T) {
	t.Parallel()
	python := st.Surface(t, "py")
	for library, assumed := range map[string]bool{"mock/__init__.py": false, "tests/mock.py": true} {
		var trees []*syntax.Tree
		files := map[string]string{library: "class Mock:\n    pass\n", "tests/test_a.py": "import mock\n\nx = mock.Mock()\n"}
		if !assumed {
			files["setup.py"] = "import setuptools\n"
		}
		for name, source := range files {
			tree, err := syntax.Parse(name, python, []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
		}
		p := resolve.New(trees, nil, frameworks.Builtin(), nil)
		tree, _ := p.Tree("tests/test_a.py")
		e, ok := Read(Context{Program: p, Set: frameworks.Builtin()}, tree.Root().All(syntax.PartItems)[1].One(syntax.PartValues))
		if !ok || e.Steps[0].Row.Effect != "double" || (len(e.Steps[0].Assumed) > 0) != assumed {
			t.Errorf("%s: got %+v", library, e)
		}
	}
}
