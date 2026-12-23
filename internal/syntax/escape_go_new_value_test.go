package syntax_test

import (
	"runtime/debug"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// new with a value is read as any other call is.
func TestGoNewOfAValue(t *testing.T) {
	const table = "package p\n\nfunc TestF(t *testing.T) {\n\tfor _, c := range []struct {\n\t\tname string\n\t\tin   *string\n\t}{\n\t\t{\"a\", new(\"x\")},\n\t\t{name: \"b\", in: new(f(1))},\n\t} {\n\t\tt.Run(c.name, func(t *testing.T) { g(t, c.in) })\n\t}\n}\n"
	sources := []string{
		table,
		"//go:build linux\n\npackage p\n\nvar a = new(1)\n",
		"package p\n\nvar a = new /* b */ (\n\t1, // c\n)\n",
		"package p\n\nvar é, a = \"é new(1)\", new(1)\n",
		"package p\n\nfunc new(a, b int) {}\n\nfunc F() { new(1, 2) }\n",
	}
	for _, value := range []string{
		`"x"`, "`x`", "1", "-1", "1.5", "'a'", "f()", "a.f(1)", "T{}", "T{a: 1}", "[]int{1}", "map[string]int{}", "struct{ a int }{1}", "&T{}", "a + b", "a == b", "!a", "<-a",
		"a.b.c", "a[0]", `a["b"]`, "a[i+1]", "a[i](1)", "a[b](1)", "*f()", "(<-a)", "a[1:]", "a.(T)", "[]byte(a)", "func() {}", "func() int { return 1 }()", "(1)", "new(1)", "new(new(T{}))", "new(f(new(T)))", "f[int](1)",
	} {
		sources = append(sources, "package p\n\nfunc F() {\n\ta := new("+value+")\n\tg(a, new("+value+"))\n}\n")
	}
	for _, source := range sources {
		got := parse(t, source)
		if len(got.Losses()) > 0 {
			t.Errorf("%s\nis not read:\n%s", source, String(got.Root()))
			continue
		}
		// new(T) inside is read the same way in both.
		common := strings.NewReplacer("new(T)", "new(T)", "new", "neu").Replace(source)
		want := strings.ReplaceAll(String(parse(t, common).Root()), "neu", "new")
		if String(got.Root()) != want {
			t.Errorf("%s\ngot\n%s\nwant\n%s", source, String(got.Root()), want)
		}
	}
}

// What can be a type stays one, beside a value and without one.
func TestGoNewOfAType(t *testing.T) {
	for _, of := range []string{"T", "p.T", "*T", "[]T", "[2]T", "map[string]T", "chan T", "func(T) T", "struct{ a T }", "interface{ F() }", "G[T]", "G[p.T, *T]", "G[func()]", "G[[]T, map[T]T]", "[]func() (T, error)", "<-chan T", "chan<- T", "func()", "p.G[T]", "(T)"} {
		for _, beside := range []string{"", "\tg(new(1))\n"} {
			tree := parse(t, "package p\n\nfunc F() {\n\tf(new("+of+"))\n"+beside+"}\n")
			types := 0
			walk(tree.Root(), func(n syntax.Node) {
				if n.Kind() == syntax.Argument && n.One(syntax.PartValue).Kind() == syntax.Type {
					types++
				}
			})
			if len(tree.Losses()) > 0 || types != 1 {
				t.Errorf("new(%s): got\n%s", of, String(tree.Root()))
			}
		}
	}
	for of, want := range map[string]syntax.Kind{"true": syntax.Literal, "false": syntax.Literal, "truth": syntax.Type} {
		var got syntax.Kind
		walk(parse(t, "package p\n\nvar a = new("+of+")\n").Root(), func(n syntax.Node) {
			if n.Kind() == syntax.Argument {
				got = n.One(syntax.PartValue).Kind()
			}
		})
		if got != want {
			t.Errorf("new(%s): got %s, want %s", of, got, want)
		}
	}
}

// Another error in the file is a loss still.
func TestGoNewBesideAnError(t *testing.T) {
	for source, want := range map[string]bool{
		"package p\n\nfunc F() { f(new(1)) }\n\nfunc G() { f(1 }\n":  true,
		"package p\n\nfunc F() { f(new(1 2)) }\n":                    true,
		"package p\n\nfunc F() { f(make(1)) }\n":                     true,
		"package p\n\nfunc F() { f(new(1)) }\n\nfunc G() { f(1) }\n": false,
	} {
		tree := parse(t, source)
		if got := len(tree.Losses()) > 0; got != want {
			t.Errorf("%s\nhas a loss: %v\n%s", source, got, String(tree.Root()))
		}
	}
}

// The comments are those of the tree that is read.
func TestGoNewKeepsTheComments(t *testing.T) {
	const source = "package p\n\nvar a = new(1)\n\n// F is here.\nfunc F() {\n\tf(new(\"x\"))\n}\n"
	count := 0
	walk(parse(t, source).Root(), func(n syntax.Node) {
		if n.Kind() == syntax.Function {
			count += len(n.Tree().Comments(n))
		}
	})
	if count != 1 {
		t.Errorf("got %d comments on the function", count)
	}
}

// Reading an argument to its end takes no stack, and what is too deep is left.
func TestGoNewOfDeepSource(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	const n = 100_000
	for name, value := range map[string]string{
		"calls":    strings.Repeat("new(", n) + "1" + strings.Repeat(")", n),
		"brackets": strings.Repeat("(", n) + "1" + strings.Repeat(")", n),
		"indexes":  strings.Repeat("a[", n) + "1" + strings.Repeat("]", n),
		"pointers": strings.Repeat("*", n) + "f()",
		"unclosed": strings.Repeat("new(", n),
	} {
		if parse(t, "package p\n\nvar a = new("+value+")\n").Root().Kind() != syntax.Module {
			t.Errorf("%s: no file", name)
		}
	}
}
