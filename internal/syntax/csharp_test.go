package syntax_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestCsharpFlags(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		flag    syntax.Flag
		src     string
		control string
	}{
		{syntax.IsEverywhere, "global using System;", "using System;"},
		{syntax.IsEverywhere, "global using static A.B;", "using static A.B;"},
		{syntax.IsCopied, "struct A { }", "class A { }"},
		{syntax.IsCopied, "record struct A(int B);", "record class A(int B);"},
		{syntax.IsCopied, "enum A { B }", "interface A { }"},
	} {
		for src, want := range map[string]bool{c.src: true, c.control: false} {
			tree, err := syntax.Parse("x.cs", Surface(t, "cs"), []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if got := flagged(tree, c.flag); got != want {
				t.Errorf("%s: %s is %v", src, c.flag, got)
			}
		}
	}
}

func flagged(tree *syntax.Tree, flag syntax.Flag) (found bool) {
	walk(tree.Root(), func(n syntax.Node) { found = found || n.Has(flag) })
	return found
}

// A global alias of a constructed type is no import, and nothing in the tree can say it.
func TestCsharpGlobalAliasIsOpaque(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]syntax.Kind{"global using A = B<int>;": syntax.Opaque, "using A = B<int>;": syntax.Class} {
		tree, err := syntax.Parse("x.cs", Surface(t, "cs"), []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if got := tree.Root().Children()[0].Kind(); got != want {
			t.Errorf("%s: %s", src, got)
		}
	}
}
