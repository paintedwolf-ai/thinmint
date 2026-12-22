// Package syntaxtest builds common trees by hand, so that a stage after the
// parser can be tested without a mapping, and prints trees to compare them.
package syntaxtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Option adds something to a node.
type Option func(*syntax.Draft)

// N makes a node of any kind.
func N(kind syntax.Kind, options ...Option) *syntax.Draft {
	d := &syntax.Draft{Kind: kind, Attrs: map[syntax.Attr]string{}, Parts: map[syntax.Part][]*syntax.Draft{}}
	for _, o := range options {
		o(d)
	}
	return d
}

// P puts children in a part.
func P(part syntax.Part, children ...*syntax.Draft) Option {
	return func(d *syntax.Draft) { d.Parts[part] = append(d.Parts[part], children...) }
}

// A sets an attribute.
func A(name syntax.Attr, value string) Option {
	return func(d *syntax.Draft) { d.Attrs[name] = value }
}

// F sets flags or modifiers.
func F(flags ...syntax.Flag) Option {
	return func(d *syntax.Draft) { d.Flags = append(d.Flags, flags...) }
}

// Name makes a use of a name.
func Name(text string) *syntax.Draft { return N(syntax.Name, A(syntax.AttrText, text)) }

// Lit makes a complete literal.
func Lit(form, value string) *syntax.Draft {
	return N(syntax.Literal, A(syntax.AttrForm, form), A(syntax.AttrValue, value), F(syntax.IsComplete))
}

// Number makes a complete number of the kind that number names.
func Number(number, value string) *syntax.Draft {
	d := Lit("number", value)
	d.Attrs[syntax.AttrNumber] = number
	return d
}

// Dot makes object.name.
func Dot(object *syntax.Draft, name string) *syntax.Draft {
	return N(syntax.Member, P(syntax.PartObject, object), P(syntax.PartName, Name(name)))
}

// Call makes a plain call.
func Call(callee *syntax.Draft, arguments ...*syntax.Draft) *syntax.Draft {
	call := N(syntax.Call, A(syntax.AttrForm, "plain"), P(syntax.PartCallee, callee))
	for _, a := range arguments {
		if a.Kind != syntax.Argument {
			a = N(syntax.Argument, P(syntax.PartValue, a))
		}
		P(syntax.PartArguments, a)(call)
	}
	return call
}

// Let declares a name with a value.
func Let(name string, value *syntax.Draft) *syntax.Draft {
	return N(syntax.Binding, F(syntax.IsDeclares), P(syntax.PartTargets, Name(name)), P(syntax.PartValues, value))
}

// Block makes a block.
func Block(items ...*syntax.Draft) *syntax.Draft {
	return N(syntax.Block, P(syntax.PartItems, items...))
}

// Func makes a function without parameters.
func Func(name string, body ...*syntax.Draft) *syntax.Draft {
	return N(syntax.Function, A(syntax.AttrName, name), P(syntax.PartBody, Block(body...)))
}

// File makes the tree of a file with these items. Each node starts on a line of
// its own, in the order of evaluation, so that positions can be compared.
func File(t testing.TB, s *language.Surface, path string, items ...*syntax.Draft) *syntax.Tree {
	t.Helper()
	root := N(syntax.Module, P(syntax.PartItems, items...))
	lines := place(root, 0)
	tree, err := syntax.Build(path, s, strings.Repeat("\n", lines), root)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// Surface returns the named surface with the rules it declares.
func Surface(t testing.TB, name string) *language.Surface {
	t.Helper()
	for _, s := range language.Surfaces() {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("there is no surface %q", name)
	return nil
}

func place(d *syntax.Draft, at int) int {
	start := at
	at++
	for _, p := range d.Kind.Parts() {
		for _, child := range d.Parts[p] {
			at = place(child, at)
		}
	}
	d.Span = syntax.Span{Line: start + 1, Column: 1, Start: start, End: at}
	return at
}

// String prints a node and what it holds, without positions.
func String(n syntax.Node) string {
	var b strings.Builder
	write(&b, n, "", 0)
	return b.String()
}

func write(b *strings.Builder, n syntax.Node, part string, depth int) {
	fmt.Fprintf(b, "%s%s%s%s\n", strings.Repeat("  ", depth), part, n.Kind(), n.Attributes())
	for _, p := range n.Parts() {
		for _, child := range n.All(p) {
			write(b, child, string(p)+": ", depth+1)
		}
	}
}
