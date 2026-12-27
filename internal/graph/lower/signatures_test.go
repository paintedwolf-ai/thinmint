package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestSignatureAndParameterEffects(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		runs         bool
	}{
		{"method", "function start(h: {accept(n: number):void}) {}", false},
		{"invoke", "function start(h: {accept(n: number):void}) { h.accept(3); }", true},
		{"default", "function start(h: {accept(n: number):void}, value = h.accept(3)) {}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			surf := st.Surface(t, "ts")
			tree, err := syntax.Parse("start.ts", surf, []byte(tc.source))
			if err != nil || len(tree.Losses()) != 0 {
				t.Fatalf("parse failed: %v", err)
			}
			set := frameworks.Builtin()
			p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
			b := summarizer{Lowerer: New(p, set, nil), rules: &surf.Rules, partial: map[syntax.Node]*summary{}}
			s := b.summarize(tree.Root().One(syntax.PartItems))
			if s.hides || s.callsBack != tc.runs || s.open != tc.runs {
				t.Fatalf("hidden effects %t, callback %t, unresolved %t", s.hides, s.callsBack, s.open)
			}
		})
	}
}
