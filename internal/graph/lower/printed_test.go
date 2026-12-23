package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// A test that loads what it is told to can load any file. If one of the project
// replaces the output, that is an assumption, and else there is none.
func TestOutputThatAnotherFileMayReplace(t *testing.T) {
	for other, want := range map[string]string{
		"import sys\nsys.stdout = None\n":       "other.py",
		"import sys\nwas = sys.stdout\n":        "",
		"import sys\nsys.stdout.write(\"x\")\n": "",
		"print(\"starting\")\n":                 "",
	} {
		sources := map[string]string{
			"other.py":     other,
			"test_shop.py": "import importlib\nfrom shop import total\n\nimportlib.import_module(NAME)\n\n\ndef test_total():\n    if total(1) != 2:\n        print(\"wrong\")\n",
		}
		var trees []*syntax.Tree
		for _, path := range []string{"other.py", "test_shop.py"} {
			surface, _ := language.ForPath(path)
			tree, err := syntax.Parse(path, surface, []byte(sources[path]))
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
		}
		set := frameworks.Builtin()
		p := resolve.New(trees, nil, set, nil)
		tests, _, err := New(p, set, lifecycle.New(p, set, nil)).File(trees[1])
		if err != nil || len(tests) != 1 {
			t.Fatalf("%d tests and %v", len(tests), err)
		}
		got := ""
		if i := slices.IndexFunc(tests[0].Assumed, func(a graph.Assumption) bool { return a.Reason == string(resolve.StreamKept) }); i >= 0 {
			got = tests[0].Assumed[i].Span.Path
		}
		inert := slices.ContainsFunc(tests[0].Checks, func(c *graph.Check) bool { return c.Kind == "inert" && c.Variant == "output_only" })
		if got != want || !inert {
			t.Errorf("%q: relies on %q, want %q; the comparison only decides what is written: %v", other, got, want, inert)
		}
	}
}
