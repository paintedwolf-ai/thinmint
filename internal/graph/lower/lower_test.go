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

// A file whose test cannot be read is an error with its name, not a file
// without tests.
func TestPanicNamesTheFile(t *testing.T) {
	for _, surface := range []string{"py", "js"} {
		for name, fails := range map[string]bool{"a": false, "bad": true} {
			tree := st.File(t, st.Surface(t, surface), "suite", st.Func("test", on("check", name)))
			fn := tree.Root().All(syntax.PartItems)[0]
			l := with(broken{written{tree.Root()}})
			found := &lifecycle.Test{Name: "test", Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}}
			tests, err := l.tests([]*lifecycle.Test{found}, tree.Path())
			if fails != (err != nil) || fails != (len(tests) == 0) {
				t.Errorf("%s: %s gave %d tests and %v", surface, name, len(tests), err)
			}
			if fails && !strings.Contains(err.Error(), tree.Path()) {
				t.Errorf("%s: the error does not name the file: %v", surface, err)
			}
		}
	}
}
