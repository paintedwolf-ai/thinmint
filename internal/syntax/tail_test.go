package syntax_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestBlockTailTerminators(t *testing.T) {
	for _, tc := range []struct {
		body    string
		discard bool
	}{
		{"[7; 2]", false},
		{"[7; 2];", true},
		{"{ 7 }", false},
		{"{ 7 };", true},
		{"let x = 7;", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			tree, err := syntax.Parse("src/lib.rs", syntaxtest.Surface(t, "rs"), []byte("fn f() { "+tc.body+" /* end */ }"))
			if err != nil {
				t.Fatal(err)
			}
			block := tree.Root().One(syntax.PartItems).One(syntax.PartBody)
			if block.Kind() != syntax.Block || block.Has(syntax.DiscardsTail) != tc.discard {
				t.Errorf("got %s, discarded %t", block.Kind(), block.Has(syntax.DiscardsTail))
			}
		})
	}
}
