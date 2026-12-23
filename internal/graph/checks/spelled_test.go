package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// GoogleTest makes a text of the name of a test after macros are replaced. The
// tags of Catch2 are an expression, so a name there is no text.
func TestSpelledArgument(t *testing.T) {
	t.Parallel()
	const spelled = "void f() { TEST(Shop, NAME); }\n"
	for name, c := range map[string]struct{ source, want string }{
		"disabled":                      {strings.Replace(spelled, "NAME", "DISABLED_Sells", 1), "DISABLED_Sells"},
		"enabled":                       {strings.Replace(spelled, "NAME", "Sells", 1), "Sells"},
		"macro":                         {"#define NAME DISABLED_Sells\n" + spelled, "DISABLED_Sells"},
		"macro of another name":         {"#define OTHER DISABLED_Sells\n" + spelled, "NAME"},
		"macro of a macro":              {"#define OTHER DISABLED_Sells\n#define NAME OTHER\n" + spelled, "DISABLED_Sells"},
		"macro in the arms of an #if":   {"#if defined(_WIN32)\n#define NAME DISABLED_Sells\n#else\n#define NAME Sells\n#endif\n" + spelled, "?"},
		"macro in the one arm of #if":   {"#ifdef _WIN32\n#define NAME DISABLED_Sells\n#endif\n" + spelled, "?"},
		"two definitions":               {"#define NAME DISABLED_Sells\n#undef NAME\n#define NAME Sells\n" + spelled, "?"},
		"macro of nothing":              {"#define NAME\n" + spelled, "?"},
		"macro where a name is a value": {"#define NAME DISABLED_Sells\nvoid f() { CASE(Shop, NAME); }\n", "?"},
	} {
		s := st.Surface(t, "cpp")
		tree, err := syntax.Parse("x.cc", s, []byte(c.source))
		if err != nil || len(tree.Losses()) > 0 {
			t.Errorf("%s: %v, losses %v", name, err, tree.Losses())
			continue
		}
		var call syntax.Node
		var find func(syntax.Node)
		find = func(n syntax.Node) {
			if n.Kind() == syntax.Call && (n.One(syntax.PartCallee).Name() == "TEST" || n.One(syntax.PartCallee).Name() == "CASE") {
				call = n
			}
			for _, k := range n.Children() {
				find(k)
			}
		}
		find(tree.Root())
		if !call.Valid() {
			t.Errorf("%s: no call in the tree", name)
			continue
		}
		at := frameworks.Source{From: "argument", Position: 1, Spelled: call.One(syntax.PartCallee).Name() == "TEST"}
		got := "?"
		if v := newCall(&reader{names: fake{}, set: frameworks.Builtin(), surface: "cpp", known: func(syntax.Node) (Held, bool) { return Held{}, false }}, link{node: call, arguments: call.All(syntax.PartArguments)}).facts().Value(at); v.Known {
			got = v.Constant.Text
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}
