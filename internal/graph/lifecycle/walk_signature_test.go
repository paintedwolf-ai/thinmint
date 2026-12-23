package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestAnonymousClassMemberSignatureDoesNotPanic verifies that a real TypeScript
// interface call signature (which maps to an anonymous bodyless syntax.Function
// member inside syntax.Class) does not nil-deref during walkClass. It covers:
//  1. the actual registered default TS surface (verifying discovery reaches the
//     registration after the signature and preserves the surface's declared
//     Unresolved uncertainty),
//  2. an opt-in resolver-enabled TS surface (verifying full Vitest test
//     discovery after the signature), and
//  3. a paired control whose anonymous syntax.Function member has a body (so
//     dropping initializer traversal fails the control).
func TestAnonymousClassMemberSignatureDoesNotPanic(t *testing.T) {
	t.Parallel()
	const tsSource = "import { test } from 'vitest'\n\n" +
		"export interface Formatter {\n" +
		"  (input: string): string\n" +
		"}\n" +
		"test('after signature', () => {})\n"

	t.Run("default registered ts surface preserves unresolved uncertainty after signature", func(t *testing.T) {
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
		if len(tests) != 0 {
			t.Errorf("expected 0 resolved tests on default Unresolved TS surface, got %q", under(tests))
		}
		if len(open) != 1 {
			t.Fatalf("expected 1 open registration after signature under default Unresolved TS surface, got %d (%+v)", len(open), open)
		}
		got := open[0]
		if !got.Declaration.Valid() || got.Declaration.Kind() != syntax.Call {
			t.Errorf("expected open declaration to be a valid Call, got valid=%v kind=%v", got.Declaration.Valid(), got.Declaration.Kind())
		}
		if got.Declaration.Span().Start <= iface.Span().End {
			t.Errorf("expected open declaration start (%d) after interface end (%d)", got.Declaration.Span().Start, iface.Span().End)
		}
		if got.Missing.Outcome != resolve.Unknown || got.Missing.Reason == "" {
			t.Errorf("expected Missing.Outcome==Unknown with nonempty Reason, got %+v", got.Missing)
		}
	})

	t.Run("opt-in resolved ts surface discovers test after signature", func(t *testing.T) {
		t.Parallel()
		surf := *st.Surface(t, "ts")
		surf.Unresolved = "" // opt-in resolver exercise, distinct from default registered TS surface
		tree, err := syntax.Parse("a.test.ts", &surf, []byte(tsSource))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) != 0 {
			t.Fatalf("expected 0 parse losses, got %d", len(tree.Losses()))
		}
		if _, ok := findAnonymousFunctionClass(tree.Root(), false); !ok {
			t.Fatal("fixture did not produce an anonymous bodyless Function member inside Class")
		}
		set := frameworks.Builtin()
		scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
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
