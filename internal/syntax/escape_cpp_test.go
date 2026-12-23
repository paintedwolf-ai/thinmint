package syntax_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func parseCpp(t *testing.T, src string) *syntax.Tree {
	t.Helper()
	tree, err := syntax.Parse("x.cpp", Surface(t, "cpp"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// macros returns the calls of name, with or without a block.
func macros(tree *syntax.Tree, name string) (out []syntax.Node) {
	walk(tree.Root(), func(n syntax.Node) {
		if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Attr(syntax.AttrText) == name {
			out = append(out, n)
		}
	})
	return out
}

func TestCppMacroTakesTheBlockAfterIt(t *testing.T) {
	t.Parallel()
	tree := parseCpp(t, "CASE(a, \"b\") {\n  PART(\"c\") { f(1); }\n}\nvoid g() { h(2); }\n")
	outer, inner := macros(tree, "CASE"), macros(tree, "PART")
	if len(outer) != 1 || len(inner) != 1 || inner[0].Parent().Parent() != outer[0] {
		t.Fatalf("got %s", String(tree.Root()))
	}
	want := File(t, Surface(t, "cpp"), "x.cpp", Block(Call(Name("f"), Number("integer", "1")))).Root().Children()[0]
	if got := inner[0].One(syntax.PartBlock); String(got) != String(want) {
		t.Errorf("got %s, want %s", String(got), String(want))
	}
	if calls := macros(tree, "h"); len(calls) != 1 || calls[0].Attr(syntax.AttrForm) != "plain" {
		t.Errorf("an ordinary call reads as %v", calls)
	}
}

// The escape parses changed text. Every span must still point at the source.
func TestCppSpansSurviveMacros(t *testing.T) {
	t.Parallel()
	src := "/* é */ CASE(one) {\n  PART(\"a\") { int x = = 1; inner1(x); }\n  OTHER(int, {\n    deep2(3);\n  });\n}\nCASE(two) { last4(5); }\n"
	tree := parseCpp(t, src)
	seen := map[string]bool{}
	walk(tree.Root(), func(n syntax.Node) {
		if n.Kind() != syntax.Name || n.Attr(syntax.AttrText) == "int" {
			return
		}
		name, s := n.Attr(syntax.AttrText), n.Span()
		seen[name] = true
		if got := src[s.Start:s.End]; got != name {
			t.Errorf("%q is at %q", name, got)
		}
		if want := 1 + strings.Count(src[:s.Start], "\n"); s.Line != want {
			t.Errorf("%q is on line %d, want %d", name, s.Line, want)
		}
	})
	for _, name := range []string{"CASE", "PART", "inner1", "OTHER", "deep2", "last4"} {
		if !seen[name] {
			t.Errorf("%q is not in the tree", name)
		}
	}
	if len(tree.Losses()) == 0 {
		t.Error("the error in the body is not reported")
	}
}

// With #if around half of a block no reading is right, and none is claimed.
func TestCppHalfOfABlock(t *testing.T) {
	t.Parallel()
	tree := parseCpp(t, "#if X\nCASE(one) {\n#else\nCASE(two) {\n#endif\n  f(1);\n}\nCASE(three) { g(2); }\n")
	if len(tree.Losses()) == 0 {
		t.Error("nothing is reported")
	}
	for _, name := range []string{"f", "g"} {
		if len(macros(tree, name)) != 1 {
			t.Errorf("%s is not in the tree", name)
		}
	}
}

// Macros inside macros parse again at each level. The work has a limit.
func TestCppNestedMacrosEnd(t *testing.T) {
	t.Parallel()
	const n = 3000
	tree := parseCpp(t, strings.Repeat("P(1) {", n)+strings.Repeat("}", n))
	incomplete := false
	walk(tree.Root(), func(n syntax.Node) {
		incomplete = incomplete || n.Kind() == syntax.Opaque && !n.Has(syntax.IsComplete)
	})
	if !incomplete {
		t.Error("the source past the limit is not reported")
	}
}

func TestCppDeclarators(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"int (*pick(int a))(int);": "function",
		"int *const &r = p;":       "reference",
		"static_cast<int>(a);":     "conversion",
	} {
		found := false
		walk(parseCpp(t, "void f() { "+src+" }\n"+src+"\n").Root(), func(n syntax.Node) {
			found = found || string(n.Kind()) == want || n.Attr(syntax.AttrForm) == want
		})
		if !found {
			t.Errorf("%s holds no %s", src, want)
		}
	}
}

func TestCppFlags(t *testing.T) {
	t.Parallel()
	flagged := func(src string, f syntax.Flag) bool {
		found := false
		walk(parseCpp(t, src).Root(), func(n syntax.Node) {
			found = found || (n.Kind() == syntax.Class || n.Kind() == syntax.Binding) && n.Has(f)
		})
		return found
	}
	for src, want := range map[string]bool{
		"enum E { A };":                     true,
		"enum class E { A };":               false,
		"namespace { int x; }":              true,
		"inline namespace n { int x; }":     true,
		"namespace n { int x; }":            false,
		"struct S { union { int i; }; };":   true,
		"struct S { union { int i; } u; };": false,
	} {
		if flagged(src, syntax.IsUnscoped) != want {
			t.Errorf("%s: unscoped is not %v", src, want)
		}
	}
	for src, want := range map[string]bool{"void f() { static int n = 0; }": true, "void f() { int n = 0; }": false, "static int n = 0;": false} {
		if flagged(src, syntax.IsStatic) != want {
			t.Errorf("%s: static is not %v", src, want)
		}
	}
}

func TestCppCapturesCopyOrShare(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"x": "copy", "&x": "reference", "z = x": "copy", "&z = x": "reference", "this": "reference", "*this": "copy", "=, this": "reference", "=, *this": "copy",
	} {
		got := ""
		walk(parseCpp(t, "auto f = ["+source+"]() {};").Root(), func(n syntax.Node) {
			if n.Kind() == syntax.Entry {
				got += n.Attr(syntax.AttrBy)
			}
		})
		if got != want {
			t.Errorf("[%s]: got %q", source, got)
		}
	}
}

// The compiler drops the arm that if constexpr does not take.
func TestCppConstexprIfIsDecidedByTheBuild(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{"if constexpr (N > 1) f(); else g();": "build", "if (N > 1) f(); else g();": ""} {
		walk(parseCpp(t, "void t() { "+source+" }").Root(), func(n syntax.Node) {
			if got := n.Attr(syntax.AttrDecided); n.Kind() == syntax.Branch && got != want {
				t.Errorf("%s: got %q", source, got)
			}
		})
	}
}

// Whether < opens template arguments depends on what stands before it.
func TestCppShiftAfterLess(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]bool{
		"a < (b) >> (c)": true, "a < b >> c": true, "i < 8 >> 1": true, "N::a < (b) >> (c)": true, "a < (b) >>= (c)": true,
		"v<T> > 3": false, "a < c": false, "(b) >> (c)": false, "a.b < (c) >> (d)": false, "a < (b >> c)": false,
	} {
		lost := false
		walk(parseCpp(t, "void f() { x = "+source+"; }").Root(), func(n syntax.Node) {
			lost = lost || n.Kind() == syntax.Opaque || n.Kind() == syntax.Loss
		})
		if lost != want {
			t.Errorf("%s: incomplete is %v", source, lost)
		}
	}
}
