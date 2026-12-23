package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// A runner of JavaScript can load a setup file that no test names. If such a file
// replaces the console, that is an assumption, and else there is none.
func TestOutputThatAnUnnamedFileMayReplace(t *testing.T) {
	for setup, want := range map[string]string{
		"console.log = () => {};\n":    "setup.js",
		"const was = console.log;\n":   "",
		"console.log(\"starting\");\n": "",
		"other.log = () => {};\n":      "",
	} {
		sources := map[string]string{
			"setup.js":     setup,
			"shop.test.js": "import { test } from \"vitest\";\nimport { total } from \"shop\";\n\ntest(\"total\", () => {\n  if (total(1) !== 2) {\n    console.log(\"wrong\");\n  }\n});\n",
		}
		var trees []*syntax.Tree
		for _, path := range []string{"setup.js", "shop.test.js"} {
			surface, _ := language.ForPath(path)
			tree, err := syntax.Parse(path, surface, []byte(sources[path]))
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
		}
		set := frameworks.Builtin()
		tests, _, err := New(resolve.New(trees, nil, set, nil), set, nil).File(trees[1])
		if err != nil || len(tests) != 1 {
			t.Fatalf("%d tests and %v", len(tests), err)
		}
		got := ""
		if i := slices.IndexFunc(tests[0].Assumed, func(a graph.Assumption) bool { return a.Reason == string(resolve.StreamKept) }); i >= 0 {
			got = tests[0].Assumed[i].Span.Path
		}
		inert := slices.ContainsFunc(tests[0].Checks, func(c *graph.Check) bool { return c.Kind == "inert" && c.Variant == "output_only" })
		if got != want || !inert {
			t.Errorf("%q: relies on %q, want %q; the comparison only decides what is written: %v", setup, got, want, inert)
		}
	}
}
