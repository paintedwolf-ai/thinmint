package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// macros resolves every name to a macro of one crate.
type macros struct {
	written
	crate string
}

func (m macros) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Call {
		n = n.One(syntax.PartCallee)
	}
	return resolve.Identity{Outcome: resolve.External, Module: m.crate, Members: []string{n.Name()}}
}

func TestRustRows(t *testing.T) {
	t.Parallel()
	x := func() draft { return st.Name("x") }
	for name, c := range map[string]struct {
		crate  string
		source draft
		want   string
	}{
		"equal":                  {"std", bare("assert_eq", x(), num("3")), "equal(x expected:3)"},
		"debug":                  {"core", bare("debug_assert_ne", x(), num("3")), "not_equal(x expected:3)"},
		"message and its values": {"std", bare("assert", x(), text("{}"), st.Name("y")), "truthy(x item:{} item:y)"},
		"another crate":          {"pretty_assertions", bare("assert_str_eq", x(), num("3")), "equal(x expected:3)"},
		"crate without a row":    {"mine", bare("assert_eq", x(), num("3")), "nothing"},
		"pattern":                {"assert_matches", bare("assert_matches", x(), st.Name("A")), "variant(x expected:A)"},
		"one operand":            {"std", bare("assert_eq", x()), "equal(x)?"},
	} {
		tree := st.File(t, st.Surface(t, "rs"), "x", c.source)
		in := Context{Program: macros{crate: c.crate}, Set: frameworks.Builtin()}
		if got := said(Read(in, tree.Root().One(syntax.PartItems))); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
	tree := st.File(t, st.Surface(t, "rs"), "x", bare("matches", x(), st.Name("A")))
	e, ok := Read(Context{Program: macros{crate: "std"}, Set: frameworks.Builtin()}, tree.Root().One(syntax.PartItems))
	if !ok || e.Value.Is != "passed" || check(e.Steps[0]) != "variant(x expected:A)" {
		t.Errorf("matches: got %+v", e)
	}
}
