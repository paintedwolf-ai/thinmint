package resolve

import (
	"fmt"
	"slices"
	"testing"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func (w words) matches(got []occurrence, want ...syntax.Node) bool {
	return slices.EqualFunc(got, want, func(o occurrence, n syntax.Node) bool { return w.node(o) == n })
}

// Local searches and project-wide searches use the same occurrences, with
// separate file boundaries even when declarations shadow a shared name.
func TestNameIndexWindows(t *testing.T) {
	t.Parallel()
	trees, support := parsed(t, map[string]string{
		"go.mod": "module ex.com/m\n",
		"a.go":   "package m\nfunc first() {\n _ = &item //1\n item++ //2\n}\nfunc second(item int) {\n item++\n}\n",
		"b.go":   "package m\nvar item int\n",
		"c.go":   "package m\nfunc last() {\n item--\n _ = &item //5\n}\n",
	})
	slices.Reverse(trees)
	p := New(trees, support, nil, nil)
	w := p.words()
	all := w.that(Binding{Name: "item"})
	if len(all) != cap(all) {
		t.Fatalf("project index has %d spare entries", cap(all)-len(all))
	}
	start := 0
	for _, file := range []string{"a.go", "b.go", "c.go"} {
		tree, _ := p.Tree(file)
		nodes := w.within("item", tree.Root())
		if len(nodes) == 0 || cap(nodes) != len(nodes) || start >= len(all) || &nodes[0] != &all[start] {
			t.Fatalf("%s does not own a bounded window at %d", file, start)
		}
		for i, o := range nodes {
			n := w.node(o)
			if n.Tree() != tree || i > 0 && w.node(nodes[i-1]).Span().Start >= n.Span().Start {
				t.Fatalf("%s has an out-of-order occurrence at %d", file, i)
			}
		}
		start += len(nodes)
	}
	if start != len(all) {
		t.Fatalf("file lookups cover %d of %d occurrences", start, len(all))
	}
	first := at(t, p, "a.go", "//1", "item")
	last := at(t, p, "c.go", "//5", "item")
	if !w.matches(w.taken("item"), first, last) {
		t.Error("address lookup must include only the two address operands in file order")
	}
	block := first.Parent()
	for block.Valid() && block.Kind() != syntax.Block {
		block = block.Parent()
	}
	got := w.that(Binding{Scope: block, Name: "item"})
	if !w.matches(got, first, at(t, p, "a.go", "//2", "item")) {
		t.Error("block lookup must exclude the other function and files")
	}
}

func TestOccurrenceOrderAndBoundaries(t *testing.T) {
	t.Parallel()
	surface, _ := language.ForPath("same.go")
	build := func() syntax.Node {
		root := &syntax.Draft{Kind: syntax.Block, Span: syntax.Span{Start: 1, End: 5}, Parts: map[syntax.Part][]*syntax.Draft{}}
		for _, start := range []int{4, 3, 1, 3, 5} {
			child := &syntax.Draft{Kind: syntax.Name, Span: syntax.Span{Start: start, End: start}, Attrs: map[syntax.Attr]string{syntax.AttrText: "x"}}
			root.Parts[syntax.PartItems] = append(root.Parts[syntax.PartItems], child)
		}
		tree, err := syntax.Build("same.go", surface, "xxxxx", root)
		if err != nil {
			t.Fatal(err)
		}
		return tree.Root()
	}
	a, b := build(), build()
	files := []*file{{tree: a.Tree(), root: a}, {tree: b.Tree(), root: b}}
	p := &Program{linkedState: &linkedState{order: files}}
	w := p.index()
	var all []syntax.Node
	for _, scope := range []syntax.Node{a, b} {
		kids := scope.Children()
		want := []syntax.Node{kids[2], kids[1], kids[3], kids[0]}
		if got := w.inTree("x", scope.Tree()); !w.matches(got, append(want, kids[4])...) {
			t.Fatalf("lost zero-width use at scope end or crossed trees: %v", got)
		}
		if got := w.that(Binding{Scope: scope, Name: "x"}); !w.matches(got, want...) {
			t.Fatalf("window changed tied order or included the end: %v", got)
		}
		all = append(all, want...)
		all = append(all, kids[4])
	}
	if !w.matches(w.that(Binding{Name: "x"}), all...) || len(w.that(Binding{Scope: build(), Name: "x"})) != 0 {
		t.Fatal("a path cannot identify a tree")
	}
}

func TestOccurrenceStorage(t *testing.T) {
	files := map[string]string{}
	for i := range 32 {
		files[fmt.Sprintf("f%d.go", i)] = fmt.Sprintf("package p\nfunc f%d(item int) { _ = &item; item++ }\n", i)
	}
	trees, support := parsed(t, files)
	p := New(trees, support, nil, nil)
	w := p.words()
	items := w.all("item")
	if len(items) != 3*len(files) || len(w.taken("item")) != len(files) || unsafe.Sizeof(items[0]) > 8 {
		t.Fatalf("%d items, %d addresses, %d bytes per occurrence", len(items), len(w.taken("item")), unsafe.Sizeof(occurrence{}))
	}
	block := w.node(w.taken("item")[0]).Parent()
	for block.Valid() && block.Kind() != syntax.Block {
		block = block.Parent()
	}
	b := Binding{Scope: block, Name: "item"}
	if len(w.that(b)) != 2 {
		t.Fatal("the block should use item twice")
	}
	if allocs := testing.AllocsPerRun(20, func() {
		for _, o := range w.that(b) {
			if w.node(o).Tree() != block.Tree() {
				t.Fatal("read an occurrence from another tree")
			}
		}
	}); allocs != 0 {
		t.Fatalf("local read allocated %g times", allocs)
	}
}

func TestOccurrenceRangesAcrossRevisions(t *testing.T) {
	shared, _ := parsed(t, map[string]string{"b.go": "package p\nfunc f(x int){ _=&x; _=x }\n"})
	inserted, _ := parsed(t, map[string]string{"a.go": "package p\nfunc g(x int){ _=x }\n"})
	before := New(shared, nil, nil, nil)
	after := New(append(slices.Clone(shared), inserted...), nil, nil, nil)
	for _, p := range []*Program{before, after, before} {
		w := p.words()
		uses, addresses := w.all("x"), w.taken("x")
		want := 3
		if p == after {
			want += 2
		}
		if len(uses) != want || len(addresses) != 1 || w.node(addresses[0]).Tree() != shared[0] || addresses[0] != uses[want-2] {
			t.Fatalf("wrong uses or address after file rank change: %v %v", uses, addresses)
		}
		if p == after && w.node(uses[0]).Tree() != inserted[0] {
			t.Fatal("missing first file")
		}
		if got := w.within("x", shared[0].Root()); !slices.Equal(got, uses[want-3:]) {
			t.Fatalf("wrong file window: %v", got)
		}
		total := 0
		for name := range w.byName {
			for _, list := range [][]occurrence{w.all(name), w.taken(name)} {
				if cap(list) != len(list) {
					t.Fatalf("append to %q can overwrite another list", name)
				}
				total += len(list)
			}
		}
		if len(w.refs) != total || cap(w.refs) != total {
			t.Fatalf("allocated %d slots for %d references", cap(w.refs), total)
		}
	}
}
