package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// A bodyless interface member must leave later registrations reachable.
// An anonymous initializer with a body can itself register a test.
func TestAnonymousClassMemberSignatureDoesNotPanic(t *testing.T) {
	t.Parallel()
	const tsSource = "import { test } from 'vitest'\n\n" +
		"export interface Formatter {\n" +
		"  (input: string): string\n" +
		"}\n" +
		"test('after signature', () => {})\n"

	t.Run("registered TypeScript discovers the test after an interface signature", func(t *testing.T) {
		t.Parallel()
		scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{"a.test.ts": tsSource})
		if len(trees) != 1 {
			t.Fatalf("expected 1 parsed tree, got %d", len(trees))
		}
		tree := trees[0]
		if len(tree.Losses()) != 0 {
			t.Fatalf("expected 0 parse losses, got %d", len(tree.Losses()))
		}
		iface, ok := findAnonymousFunctionClass(tree.Root(), false)
		if !ok {
			t.Fatal("fixture did not produce an anonymous bodyless Function member inside Class")
		}
		tests, open, err := scan.Discover(tree)
		if err != nil {
			t.Fatalf("unexpected discover error: %v", err)
		}
		if len(open) != 0 || len(tests) != 1 || under(tests) != "after signature runs" {
			t.Fatalf("discovered %q, open %v", under(tests), open)
		}
		decl := tests[0].Declaration
		if tests[0].Framework != "vitest" || !decl.Valid() || decl.Kind() != syntax.Call || decl.Span().Start <= iface.Span().End {
			t.Errorf("expected a Vitest call after the interface, got %+v", tests[0])
		}
	})

	t.Run("paired control with anonymous initializer body", func(t *testing.T) {
		t.Parallel()
		initBody := st.Func("", st.Call(dotted("v.test"), text("inside init"), arrow(nil)))
		tree := st.File(t, st.Surface(t, "ts"), "a.test.ts",
			class("SuiteBox", nil, initBody),
		)
		if _, ok := findAnonymousFunctionClass(tree.Root(), true); !ok {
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

func findAnonymousFunctionClass(n syntax.Node, wantBody bool) (syntax.Node, bool) {
	if n.Kind() == syntax.Class {
		for _, m := range n.All(syntax.PartMembers) {
			if m.Kind() == syntax.Function && m.Name() == "" && m.One(syntax.PartBody).Valid() == wantBody {
				return n, true
			}
		}
	}
	for _, c := range n.Children() {
		if found, ok := findAnonymousFunctionClass(c, wantBody); ok {
			return found, true
		}
	}
	return syntax.Node{}, false
}
