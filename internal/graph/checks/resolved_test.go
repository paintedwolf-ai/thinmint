package checks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// An explicit table can describe a project double. A bundled table with
// another member of the same module cannot give that member its meaning.
func TestPlaceOfAScannedLibrary(t *testing.T) {
	t.Parallel()
	python := st.Surface(t, "py")
	path := filepath.Join(t.TempDir(), "local.yaml")
	const table = `framework: project
surfaces: [py]
bind: [{import: mock}]
names:
  Recorder: {effect: double}
`
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	for library, assumed := range map[string]bool{"mock/__init__.py": false, "tests/mock.py": true} {
		var trees []*syntax.Tree
		files := map[string]string{library: "class Mock:\n    pass\nclass Recorder:\n    pass\n", "tests/test_a.py": "import mock\n\nx = mock.Mock()\ny = mock.Recorder()\n"}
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
		p := resolve.New(trees, nil, set, nil)
		tree, _ := p.Tree("tests/test_a.py")
		in := Context{Program: p, Set: set}
		items := tree.Root().All(syntax.PartItems)
		if e, ok := Read(in, items[1].One(syntax.PartValues)); ok {
			t.Errorf("%s: local Mock acquired a bundled role %+v", library, e)
		}
		e, ok := Read(in, items[2].One(syntax.PartValues))
		if !ok || e.Steps[0].Row.Effect != "double" || (len(e.Steps[0].Assumed) > 0) != assumed {
			t.Errorf("%s: got %+v", library, e)
		}
	}
}
