package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestAnonymousClassMemberSignatureDoesNotPanic verifies that a real TypeScript
// interface call signature (which maps to an anonymous bodyless syntax.Function
// member inside syntax.Class) does not nil-deref during walkClass, and pairs it
// with a control whose anonymous syntax.Function member has a body so dropping
// initializer traversal fails the control.
func TestAnonymousClassMemberSignatureDoesNotPanic(t *testing.T) {
	t.Parallel()

	t.Run("real ts call signature without body", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{
			"package.json": `{"devDependencies":{"vitest":"^1.0.0"}}`,
			"a.test.ts": "import { test } from 'vitest'\n\n" +
				"export interface Formatter {\n" +
				"  (input: string): string\n" +
				"}\n" +
				"test('after signature', () => {})\n",
		}
		scan, trees := scanOf(t, frameworks.Builtin(), files)
		if len(trees) != 1 {
			t.Fatalf("expected 1 parsed tree, got %d", len(trees))
		}
		tree := trees[0]
		if len(tree.Losses()) != 0 {
			t.Fatalf("expected 0 parse losses, got %d", len(tree.Losses()))
		}
		if !hasAnonymousFunctionMember(tree.Root(), false) {
			t.Fatal("fixture did not produce an anonymous bodyless Function member inside Class")
		}
		tests, open, err := scan.Discover(tree)
		if err != nil {
			t.Fatalf("unexpected discover error: %v", err)
		}
		if len(open) != 0 {
			t.Errorf("expected 0 open unclassified items, got %d", len(open))
		}
		if got := under(tests); got != "after signature runs" {
			t.Errorf("got %q, want %q", got, "after signature runs")
		}
	})

	t.Run("paired control with anonymous initializer body", func(t *testing.T) {
		t.Parallel()
		initBody := st.Func("", st.Call(dotted("v.test"), text("inside init"), arrow(nil)))
		tree := st.File(t, st.Surface(t, "ts"), "a.test.ts",
			class("SuiteBox", nil, initBody),
		)
		if !hasAnonymousFunctionMember(tree.Root(), true) {
			t.Fatal("control fixture did not produce an anonymous Function member with body inside Class")
		}
		d := &double{
			imports: map[string]string{"v": "vitest"},
			trees:   map[string]*syntax.Tree{"a.test.ts": tree},
		}
		tests, open := discover(d, frameworks.Builtin(), nil, tree)
		if len(open) != 0 {
			t.Errorf("expected 0 open unclassified items, got %d", len(open))
		}
		if got := summary(tests); got != "SuiteBox/inside init runs" {
			t.Errorf("got %q, want %q", got, "SuiteBox/inside init runs")
		}
	})
}

func hasAnonymousFunctionMember(n syntax.Node, wantBody bool) bool {
	if n.Kind() == syntax.Class {
		for _, m := range n.All(syntax.PartMembers) {
			if m.Kind() == syntax.Function && m.Name() == "" && m.One(syntax.PartBody).Valid() == wantBody {
				return true
			}
		}
	}
	for _, c := range n.Children() {
		if hasAnonymousFunctionMember(c, wantBody) {
			return true
		}
	}
	return false
}
