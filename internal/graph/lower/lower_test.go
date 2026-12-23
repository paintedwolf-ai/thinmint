package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// broken fails on one name, as a defect in the resolver would.
type broken struct{ written }

func (b broken) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Name && n.Name() == "bad" {
		panic("no such scope")
	}
	return b.written.Identity(n)
}

// A test that cannot be read is an error that names the file. The test stays and
// says that it was not read, and the others are not affected.
func TestPanicLosesOneTest(t *testing.T) {
	for _, surface := range []string{"py", "js"} {
		for name, fails := range map[string]bool{"a": false, "bad": true} {
			tree := st.File(t, st.Surface(t, surface), "suite", st.Func("test", on("check", name)), st.Func("other", on("check", "a")))
			l := with(broken{written{tree.Root()}})
			var found []*lifecycle.Test
			for _, fn := range tree.Root().All(syntax.PartItems) {
				found = append(found, &lifecycle.Test{Name: fn.Name(), Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}})
			}
			tests, err := l.tests(found, tree.Path())
			if fails != (err != nil) || len(tests) != 2 {
				t.Fatalf("%s: %s gave %d tests and %v", surface, name, len(tests), err)
			}
			if tests[0].ParseLoss() != fails || tests[0].Incomplete() != fails || tests[1].ParseLoss() || len(tests[1].Values) == 0 {
				t.Errorf("%s: %s: the test that failed is lost %v, and the other %v", surface, name, tests[0].ParseLoss(), tests[1].ParseLoss())
			}
			if fails && !strings.Contains(err.Error(), tree.Path()) {
				t.Errorf("%s: the error does not name the file: %v", surface, err)
			}
		}
	}
}

// Rows of a test are left out only once three of them have reached the bound on
// the work, and each of those says so.
func TestRowsAfterTheBound(t *testing.T) {
	const head = "import pytest\n\ndef check(n):\n    for i in range(3):\n        assert n.x\n        assert n.y\n        assert n.z\n\n"
	for name, c := range map[string]struct {
		most, unread, limited int
	}{
		"every row":           {1, 2, 7},
		"no row":              {maxWork, 0, 0},
		"rows that cost less": {0, 0, 2},
	} {
		text := head + "@pytest.mark.parametrize('n', [1, 2, 3, 4, 5])\ndef test_a(n):\n    check(make(n))\n\n" +
			"@pytest.mark.parametrize('n', [1, 2])\ndef test_b(n):\n" + strings.Repeat("    check(make(n))\n", 20)
		read := func(most int) []*graph.Test {
			surface, _ := language.ForPath("test_a.py")
			tree, err := syntax.Parse("test_a.py", surface, []byte(text))
			if err != nil {
				t.Fatal(err)
			}
			set := frameworks.Builtin()
			l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			l.budget = most
			tests, _, err := l.File(tree)
			if err != nil {
				t.Fatal(err)
			}
			return tests
		}
		all := read(maxWork)
		if len(all) != 7 {
			t.Fatalf("%d tests, not 7", len(all))
		}
		most := c.most
		if most == 0 { // between the cheap rows and the dear ones
			most = (all[0].Cost.Work + all[6].Cost.Work) / 2
		}
		unread, limited := 0, 0
		for i, x := range read(most) {
			if x.Name != all[i].Name {
				t.Errorf("%s: %s stands where %s was", name, x.Name, all[i].Name)
			}
			if x.Cost.Unread {
				unread++
			}
			if slices.Contains(x.Cost.Limits, workLimit) {
				limited++
				if !x.Incomplete() || !slices.Contains(x.Reasons, workLimit) {
					t.Errorf("%s: %s does not say that it reached the bound", name, x.Name)
				}
			}
		}
		if unread != c.unread || limited != c.limited {
			t.Errorf("%s: %d rows are not read and %d reached the bound, not %d and %d", name, unread, limited, c.unread, c.limited)
		}
	}
}
