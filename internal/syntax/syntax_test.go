package syntax_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func parse(t *testing.T, src string) *syntax.Tree {
	t.Helper()
	tree, err := syntax.Parse("x.go", Surface(t, "go"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// Each source is read as the tree written beside it.
func TestGoReadsAsTheCommonTree(t *testing.T) {
	one := func() *syntax.Draft { return Number("integer", "1") }
	add := func(a, b *syntax.Draft) *syntax.Draft {
		return N(syntax.OperatorNode, A(syntax.AttrOps, "add"), P(syntax.PartOperands, a, b))
	}
	div := func(a, b *syntax.Draft) *syntax.Draft {
		return N(syntax.OperatorNode, A(syntax.AttrOps, "div"), P(syntax.PartOperands, a, b))
	}
	index := func(object, key *syntax.Draft) *syntax.Draft {
		return N(syntax.Index, P(syntax.PartObject, object), P(syntax.PartKeys, key))
	}
	entry := func(options ...Option) *syntax.Draft { return N(syntax.Entry, options...) }
	for name, c := range map[string]struct {
		body string
		want []*syntax.Draft
	}{
		"call":             {`f(1, "a\n")`, []*syntax.Draft{Call(Name("f"), Number("integer", "1"), Lit("text", "a\n"))}},
		"parentheses":      {`((f))((1))`, []*syntax.Draft{Call(Name("f"), one())}},
		"number":           {`f(0x1)`, []*syntax.Draft{Call(Name("f"), one())}},
		"division":         {`f(7/2)`, []*syntax.Draft{Call(Name("f"), div(Number("integer", "7"), Number("integer", "2")))}},
		"real division":    {`f(7.0/2)`, []*syntax.Draft{Call(Name("f"), div(Number("real", "7"), Number("integer", "2")))}},
		"rune":             {`f('a')`, []*syntax.Draft{Call(Name("f"), Number("character", "97"))}},
		"spread":           {`f(a...)`, []*syntax.Draft{Call(Name("f"), N(syntax.Argument, A(syntax.AttrSpread, "list"), P(syntax.PartValue, Name("a"))))}},
		"member":           {`a.b.c()`, []*syntax.Draft{Call(Dot(Dot(Name("a"), "b"), "c"))}},
		"index twice":      {`f(a[b.c][d.e])`, []*syntax.Draft{Call(Name("f"), index(index(Name("a"), Dot(Name("b"), "c")), Dot(Name("d"), "e")))}},
		"index with names": {`f(a[b][c])`, []*syntax.Draft{Call(Name("f"), index(index(Name("a"), Name("b")), Name("c")))}},
		"type argument": {`f[int](1)`, []*syntax.Draft{N(syntax.Call, A(syntax.AttrForm, "plain"), P(syntax.PartCallee, Name("f")),
			P(syntax.PartTypeArguments, N(syntax.Type, A(syntax.AttrForm, "named"), P(syntax.PartName, Name("int")))), P(syntax.PartArguments, N(syntax.Argument, P(syntax.PartValue, one()))))}},
		"declare":      {`x := a + 1`, []*syntax.Draft{N(syntax.Binding, F(syntax.IsDeclares), A(syntax.AttrScope, "block"), P(syntax.PartValues, add(Name("a"), one())), P(syntax.PartTargets, Name("x")))}},
		"blank target": {`_ = a`, []*syntax.Draft{N(syntax.Binding, P(syntax.PartValues, Name("a")), P(syntax.PartTargets, N(syntax.Pattern, A(syntax.AttrForm, "any"))))}},
		"update":       {`x += 1`, []*syntax.Draft{N(syntax.Binding, A(syntax.AttrOp, "add"), P(syntax.PartValues, one()), P(syntax.PartTargets, Name("x")))}},
		"increment":    {`x++`, []*syntax.Draft{N(syntax.Binding, A(syntax.AttrOp, "add"), P(syntax.PartValues, one()), P(syntax.PartTargets, Name("x")))}},
		"else if": {`if a { f() } else if b { g() }`, []*syntax.Draft{N(syntax.Branch, P(syntax.PartArms,
			N(syntax.Arm, P(syntax.PartTest, Name("a")), P(syntax.PartBody, Block(Call(Name("f"))))),
			N(syntax.Arm, P(syntax.PartBody, Block(N(syntax.Branch, P(syntax.PartArms, N(syntax.Arm, P(syntax.PartTest, Name("b")), P(syntax.PartBody, Block(Call(Name("g")))))))))),
		))}},
		"return two": {`return 1, a`, []*syntax.Draft{N(syntax.Exit, A(syntax.AttrForm, "return"), P(syntax.PartValue,
			N(syntax.Collection, A(syntax.AttrForm, "tuple"), P(syntax.PartEntries, entry(P(syntax.PartValue, one())), entry(P(syntax.PartValue, Name("a")))))))}},
		"defer": {`defer f()`, []*syntax.Draft{N(syntax.Defer, A(syntax.AttrUntil, "function"), P(syntax.PartBody, Call(Name("f"))))}},
	} {
		t.Run(name, func(t *testing.T) {
			got := parse(t, "package p\n\nfunc F() {\n\t"+c.body+"\n}\n").Root().All(syntax.PartItems)
			want := File(t, Surface(t, "go"), "x.go", Func("F", c.want...)).Root().All(syntax.PartItems)
			if len(got) != 1 || String(got[0]) != String(want[0]) {
				t.Errorf("got\n%s\nwant\n%s", String(got[0]), String(want[0]))
			}
		})
	}
}

func walk(n syntax.Node, visit func(syntax.Node)) {
	visit(n)
	for _, c := range n.Children() {
		walk(c, visit)
	}
}

// Nothing in this repository's own source is left out of the tree.
func TestGoReadsEveryChild(t *testing.T) {
	stated := []string{
		"a jump to a label",
		"it repeats the expression of the constant before it",
		"its value is the place of the constant in its group",
	}
	files := 0
	err := filepath.WalkDir("../..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		tree := parse(t, string(src))
		walk(tree.Root(), func(n syntax.Node) {
			reason := n.Attr(syntax.AttrReason)
			if n.Kind() == syntax.Loss || len(n.All(syntax.PartUnread)) > 0 || n.Kind() == syntax.Opaque && !slices.Contains(stated, reason) {
				t.Errorf("%s:%d: %s %q: %q", path, n.Span().Line, n.Kind(), reason, tree.Source(n.Span()))
			}
		})
		return nil
	})
	if err != nil || files == 0 {
		t.Fatal(files, err)
	}
}

func TestGoBuildLineDecidesTheFile(t *testing.T) {
	branches := func(src string) (tests []string) {
		walk(parse(t, src).Root(), func(n syntax.Node) {
			if n.Attr(syntax.AttrDecided) == "build" {
				tests = append(tests, String(n.One(syntax.PartArms).One(syntax.PartTest)))
			}
		})
		return tests
	}
	linux, cgo := Name("linux"), N(syntax.OperatorNode, A(syntax.AttrOps, "not"), P(syntax.PartOperands, Name("cgo")))
	want := File(t, Surface(t, "go"), "x.go", N(syntax.OperatorNode, A(syntax.AttrOps, "and"), P(syntax.PartOperands, linux, cgo)))
	if got := branches("// About.\n\n//go:build linux && !cgo\n\npackage p\n\nfunc F() {}\n"); !slices.Equal(got, []string{String(want.Root().Children()[0])}) {
		t.Errorf("got %q", got)
	}
	for _, src := range []string{"// go:build linux\n\npackage p\n\nfunc F() {}\n", "package p\n\n//go:build linux\n\nfunc F() {}\n"} {
		if got := branches(src); got != nil {
			t.Errorf("%q: got %q", src, got)
		}
	}
}

// A condition that does not parse could be anything, so its node is not complete.
func TestGoBuildLineThatDoesNotParse(t *testing.T) {
	found := false
	walk(parse(t, "//go:build linux &&\n\npackage p\n").Root(), func(n syntax.Node) {
		if n.Kind() == syntax.Opaque {
			found = true
			if n.Has(syntax.IsComplete) {
				t.Errorf("%q is complete", n.Attr(syntax.AttrReason))
			}
		}
	})
	if !found {
		t.Error("the condition is not kept")
	}
}

// What does not parse is kept, and what holds it is not complete.
func TestLossIsKept(t *testing.T) {
	if losses := parse(t, "package p\n\nfunc F() {\n\tf(1\n}\n").Losses(); len(losses) == 0 {
		t.Error("the missing parenthesis is not reported")
	}
	if losses := parse(t, "package p\n\nfunc F() {\n\tf(1)\n}\n").Losses(); len(losses) != 0 {
		t.Errorf("got %d losses in a file that parses", len(losses))
	}
}

func TestBuildRejectsWrongShapes(t *testing.T) {
	for name, d := range map[string]*syntax.Draft{
		"kind":     {Kind: "verb"},
		"missing":  N(syntax.Await),
		"several":  N(syntax.Await, P(syntax.PartValue, Name("a"), Name("b"))),
		"wrong":    N(syntax.Branch, P(syntax.PartArms, Name("a"))),
		"flag":     N(syntax.Name, A(syntax.AttrText, "a"), F(syntax.IsDeclares)),
		"value":    N(syntax.Loop, A(syntax.AttrForm, "sometimes"), P(syntax.PartBody, Block())),
		"operator": N(syntax.OperatorNode, A(syntax.AttrOps, "add minus"), P(syntax.PartOperands, Name("a"))),
	} {
		if _, err := syntax.Build("x.go", Surface(t, "go"), "", d); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := syntax.Build("x.go", Surface(t, "go"), "", N(syntax.Await, P(syntax.PartValue, Name("a")))); err != nil {
		t.Error(err)
	}
}
