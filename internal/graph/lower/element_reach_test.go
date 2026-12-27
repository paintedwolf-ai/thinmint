package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// A fragment has no callee, but a consumer can still reach its children.
func TestElementArgumentReach(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "tsx"} {
		surf := *st.Surface(t, lang)
		surf.Unresolved = ""
		for _, tc := range []struct {
			value   string
			exposed bool
		}{
			{"<>{payload}</>", true},
			{"<Panel>{payload}</Panel>", true},
			{"payload.render()", true},
			{"<>fixed</>", false},
		} {
			tree, err := syntax.Parse("render."+lang, &surf, []byte("function paint(payload) { consume("+tc.value+") }"))
			if err != nil || len(tree.Losses()) != 0 {
				t.Fatalf("%s %s: parse failed: %v", lang, tc.value, err)
			}
			set := frameworks.Builtin()
			program := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
			b := summarizer{Lowerer: New(program, set, nil), rules: &surf.Rules, partial: map[syntax.Node]*summary{}}
			s := b.summarize(tree.Root().One(syntax.PartItems))
			exposed := false
			for _, change := range s.changes {
				if change.of == anArgument && change.param == 1 {
					exposed = true
					if !change.maybe {
						t.Errorf("%s %s: a possible write was treated as definite", lang, tc.value)
					}
				}
			}
			if exposed != tc.exposed {
				t.Errorf("%s %s: argument reach = %v, want %v", lang, tc.value, exposed, tc.exposed)
			}
		}
	}
}
