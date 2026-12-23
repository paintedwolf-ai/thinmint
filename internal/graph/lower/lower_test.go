package lower

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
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
			if tests[0].Failed() != fails || tests[0].ParseLoss() || tests[0].Incomplete() != fails || tests[1].Unread() || len(tests[1].Values) == 0 {
				t.Errorf("%s: %s: the first test failed %v with parse loss %v, and the other is unread %v", surface, name, tests[0].Failed(), tests[0].ParseLoss(), tests[1].Unread())
			}
			if fails && !strings.Contains(err.Error(), tree.Path()) {
				t.Errorf("%s: the error does not name the file: %v", surface, err)
			}
		}
	}
}
