package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestComputedOptionKeys(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "options.test." + ext
		surf, _ := language.ForPath(path)
		for _, tc := range []struct{ property, want string }{
			{"timeout", "timeout"}, {"[timeout]", "interval"}, {"['interval']", "interval"}, {"[dynamic]", ""}, {"[1]", "1"}, {"[true]", "true"}, {"[1.5]", ""}, {"[null]", "null"},
		} {
			t.Run(ext+"/"+tc.property, func(t *testing.T) {
				tree, err := syntax.Parse(path, surf, []byte("import {dynamic} from 'pkg'; const timeout='interval'; const opts={"+tc.property+": 5};"))
				if err != nil {
					t.Fatal(err)
				}
				p := resolve.New([]*syntax.Tree{tree}, nil, frameworks.Builtin(), nil)
				n := tree.Root().All(syntax.PartItems)[2].One(syntax.PartValues)
				c := newCall(&reader{names: p}, link{})
				for _, label := range []string{"timeout", "interval", "dynamic", "1", "true", "null"} {
					if f := c.member(n, label); f.present != (label == tc.want) || f.open != (tc.want == "") {
						t.Errorf("option %s present=%t open=%t", label, f.present, f.open)
					}
				}
				k, ok := p.Constant(n)
				if ok != (tc.want != "") || ok && (len(k.Keys) != 1 || k.Keys[0].Literal.Value != tc.want) {
					t.Errorf("expected constant property %q, got %v (known %t)", tc.want, k.Keys, ok)
				}
			})
		}
	}
}
