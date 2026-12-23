package resolve

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// rows stands for the framework tables.
type rows map[string][]string

func (r rows) Supplies(_, module, member string) (found, macro bool) {
	return slices.Contains(r[module], member), false
}

func (r rows) Ambient(_, name string) bool { return slices.Contains(r[""], name) }

// Result reads the rows of "gives", each a function and the type of its result.
func (r rows) Result(_ string, callee Identity) (string, bool) {
	for _, row := range r["gives"] {
		if name, result, _ := strings.Cut(row, " "); name == callee.FullName() {
			return result, true
		}
	}
	return "", false
}

// project links real source. A file that no surface reads is a support file.
func project(t *testing.T, tables rows, files map[string]string) *Program {
	t.Helper()
	trees, support := parsed(t, files)
	return New(trees, support, tables, nil)
}

func parsed(t *testing.T, files map[string]string) ([]*syntax.Tree, map[string][]byte) {
	t.Helper()
	var trees []*syntax.Tree
	support := map[string][]byte{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		surface := surfaceOf(name)
		if surface == nil {
			support[name] = []byte(files[name])
			continue
		}
		tree, err := syntax.Parse(name, surface, []byte(files[name]))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) > 0 {
			t.Fatalf("%s does not parse", name)
		}
		trees = append(trees, tree)
	}
	return trees, support
}

// answering has every surface as if its names were resolved already, so that
// the cases say what the resolver answers before anything else can use it.
var answering = sync.OnceValue(func() []*language.Surface {
	var out []*language.Surface
	for _, s := range language.Surfaces() {
		one := *s
		one.Unresolved = ""
		out = append(out, &one)
	}
	return out
})

func surfaceOf(name string) *language.Surface {
	for _, s := range answering() {
		if slices.Contains(s.Extensions, path.Ext(name)) {
			return s
		}
	}
	return nil
}

// at finds the name whose source is text on the line that ends with the mark.
func at(t *testing.T, p *Program, file, mark, text string) syntax.Node {
	t.Helper()
	tree, ok := p.Tree(file)
	if !ok {
		t.Fatalf("no tree for %s", file)
	}
	whole := tree.Source(syntax.Span{Start: 0, End: tree.Root().Span().End})
	stop := strings.Index(whole+"\n", mark+"\n")
	if stop < 0 {
		t.Fatalf("no mark %s in %s", mark, file)
	}
	start := strings.LastIndex(whole[:stop], "\n") + 1
	var found syntax.Node
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		s := n.Span()
		if !found.Valid() && int(s.Start) >= start && int(s.End) <= stop && (tree.Source(s) == text || n.Kind() == syntax.Member && strings.HasPrefix(tree.Source(s), text+"(")) &&
			(n.Kind() == syntax.Name || n.Kind() == syntax.Member) {
			found = n
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())
	if !found.Valid() {
		t.Fatalf("no name %q before %s in %s", text, mark, file)
	}
	return found
}

// said describes an identity: the place of a declaration, or a full name.
func said(id Identity) string {
	out := "unknown"
	switch id.Outcome {
	case Definite:
		tree := id.Decl.Tree()
		line := 1 + strings.Count(tree.Source(syntax.Span{Start: 0, End: id.Decl.Span().Start}), "\n")
		out = fmt.Sprintf("%s:%d %s", path.Base(tree.Path()), line, id.Decl.Kind())
	case External:
		out = "external " + id.FullName()
	}
	if len(id.Assumed) > 0 {
		out += " assumed"
	}
	return out
}

type want struct{ mark, text, is string }

func expect(t *testing.T, p *Program, file string, wants []want) {
	t.Helper()
	for _, w := range wants {
		id := p.Identity(at(t, p, file, w.mark, w.text))
		if got := said(id); got != w.is {
			t.Errorf("%s %s %s: got %s, want %s (%s)", file, w.mark, w.text, got, w.is, id.Reason)
		}
	}
}
