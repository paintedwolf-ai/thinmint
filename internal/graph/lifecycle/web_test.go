package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestImportedRegistration(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			surf := *st.Surface(t, lang)
			surf.Unresolved = ""
			parse := func(name, source string) *syntax.Tree {
				t.Helper()
				tree, err := syntax.Parse(name+"."+lang, &surf, []byte(source))
				if err != nil {
					t.Fatal(err)
				}
				if losses := tree.Losses(); len(losses) != 0 {
					t.Fatalf("parse losses in %s: %v", source, losses)
				}
				return tree
			}
			body := "{}"
			if lang == "tsx" {
				body = "<div />"
			}
			target := parse("a.test", "import { run as start } from './bridge'\nstart('renders', () => "+body+")")
			check := func(bridge, want string) {
				t.Helper()
				set := frameworks.Builtin()
				s := New(resolve.New([]*syntax.Tree{target, parse("bridge", bridge)}, nil, set, nil), set, nil)
				tests, open, err := s.Discover(target)
				if err != nil {
					t.Fatal(err)
				}
				if got := under(tests); got != want || want != "" && len(open) != 0 {
					t.Errorf("%s yielded %q, open %v, want %q", bridge, got, open, want)
				}
			}
			check("export function run(name, fn) {}", "")
			for _, runner := range []string{"vitest", "@jest/globals"} {
				names := " {test as run} from '" + runner + "'"
				check("export"+names, "renders runs")
				if lang != "js" {
					check("export type"+names, "")
				}
			}
		})
	}
}
