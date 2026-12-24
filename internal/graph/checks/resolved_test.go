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

func TestExplicitMatcherReplacement(t *testing.T) {
	const table = `framework: local
surfaces: [py]
bind: [{import: signals}, {matcher: signals, equality: true}]
names:
  ANY: {effect: check, kind: present}
`
	path := filepath.Join(t.TempDir(), "matcher.yaml")
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"signals.ANY = 4", "signals.OTHER = 4"} {
		tree, err := syntax.Parse("test_x.py", st.Surface(t, "py"), []byte("import signals\n"+change+"\nx = signals.ANY\n"))
		if err != nil {
			t.Fatal(err)
		}
		p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
		id := p.Identity(tree.Root().All(syntax.PartItems)[2].One(syntax.PartValues))
		_, _, match := set.Equal("py", id)
		near := set.Near("py", "signals", id)
		if match != near || match != (change == "signals.OTHER = 4") {
			t.Errorf("%s: matched %t, near %t", change, match, near)
		}
	}
}
