package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// reading is an expression of a file, and what is read from it.
type reading struct{ source, want string }

// literals is a program whose constants are the literals.
type literals struct{ *resolve.Program }

func (literals) Constant(n syntax.Node) (resolve.Constant, bool) { return fake{}.Constant(n) }

// readsSource parses each expression where the file has HERE, and reads it by the
// rows that come with thinmint. Without names it asks the resolver.
func readsSource(t *testing.T, surface, file string, names Names, runners []string, cases map[string]reading) {
	t.Helper()
	readsAs(t, said, surface, file, names, runners, cases)
}

// readsAs is readsSource with another way to say what was read.
func readsAs(t *testing.T, say func(Expression, bool) string, surface, file string, names Names, runners []string, cases map[string]reading) {
	t.Helper()
	set, s := frameworks.Builtin(), st.Surface(t, surface)
	at := strings.Index(file, "HERE")
	for name, c := range cases {
		tree, err := syntax.Parse("x"+s.Extensions[0], s, []byte(strings.Replace(file, "HERE", c.source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) > 0 {
			t.Errorf("%s does not parse: %s", name, c.source)
			continue
		}
		in := Context{Program: names, Set: set, Runners: runners}
		if names == nil {
			in.Program = literals{resolve.New([]*syntax.Tree{tree}, nil, set, nil)}
		}
		if got := say(Read(in, expressionAt(tree.Root(), at))); got != c.want {
			t.Errorf("%s: %s\ngot  %s\nwant %s", name, c.source, got, c.want)
		}
	}
}

// expressionAt finds the outermost call or member that starts at an offset.
func expressionAt(n syntax.Node, at int) syntax.Node {
	if n.Span().Start == at && slices.Contains([]syntax.Kind{syntax.Call, syntax.Member, syntax.OperatorNode}, n.Kind()) {
		return n
	}
	for _, c := range n.Children() {
		if found := expressionAt(c, at); found.Valid() {
			return found
		}
	}
	return syntax.Node{}
}
