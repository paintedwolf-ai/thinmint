package resolve

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Positions use the program's file order so occurrence lists contain no pointers.
type occurrence struct {
	file uint32
	pos  syntax.Position
}

// Each spelling has two adjacent lists: every use, then the address uses.
type wordRange struct{ start, split, end uint32 }

type words struct {
	order  []*file
	rank   map[*syntax.Tree]uint32
	byName map[string]wordRange
	refs   []occurrence
}

func (w words) node(o occurrence) syntax.Node {
	return w.order[o.file].tree.At(o.pos)
}

func (p *Program) occurrences(yield func(string, occurrence) bool) {
	for i, f := range p.order {
		for pos, n := range f.tree.Preorder() {
			if n.Kind() != syntax.Name && n.Kind() != syntax.Pattern {
				continue
			}
			if name := n.Name(); name != "" && !yield(name, occurrence{uint32(i), pos}) {
				return
			}
		}
	}
}

func (p *Program) index() words {
	if uint64(len(p.order)) > 1<<32 {
		panic("file rank overflow")
	}
	w := words{
		order:  p.order,
		rank:   make(map[*syntax.Tree]uint32, len(p.order)),
		byName: make(map[string]wordRange),
	}
	for i, f := range p.order {
		w.rank[f.tree] = uint32(i)
	}
	// Count both lists before allocating. The scan's syntax limit admits
	// far fewer than 2^32 slots, including two for every address.
	var total uint64
	for name, o := range p.occurrences {
		width := uint32(1)
		if pointed(w.node(o)) {
			width++
		}
		total += uint64(width)
		if total > math.MaxUint32 {
			panic("occurrence offset overflow")
		}
		r := w.byName[name]
		r.end += width
		w.byName[name] = r
	}
	w.refs = make([]occurrence, total)
	var start uint32
	for name, r := range w.byName {
		r.start, r.split, r.end = start, start, start+r.end
		w.byName[name] = r
		start = r.end
	}
	// The write cursor finishes at the start of the address list.
	for name, o := range p.occurrences {
		r := w.byName[name]
		w.refs[r.split] = o
		r.split++
		w.byName[name] = r
	}
	for _, r := range w.byName {
		w.arrange(w.refs[r.start:r.split:r.split], w.refs[r.split:r.end:r.end])
	}
	return w
}

func (w words) all(name string) []occurrence {
	r := w.byName[name]
	return w.refs[r.start:r.split:r.split]
}

func (w words) taken(name string) []occurrence {
	r := w.byName[name]
	return w.refs[r.split:r.end:r.end]
}

func (w words) arrange(list, taken []occurrence) {
	// Evaluation order can differ from source order. Keep it for equal starts.
	byStart := func(a, b occurrence) int {
		return cmp.Compare(w.node(a).Span().Start, w.node(b).Span().Start)
	}
	for len(list) > 0 {
		end := 1
		for end < len(list) && list[end].file == list[0].file {
			end++
		}
		run := list[:end]
		if !slices.IsSortedFunc(run, byStart) {
			slices.SortStableFunc(run, byStart)
		}
		if len(taken) != 0 {
			for _, o := range run {
				if pointed(w.node(o)) {
					taken[0], taken = o, taken[1:]
				}
			}
		}
		list = list[end:]
	}
}

// that lists the occurrences that may write a binding.
func (w words) that(b Binding) []occurrence {
	if !local(b) {
		return w.all(b.Name)
	}
	return w.within(b.Name, b.Scope)
}

func (w words) within(name string, scope syntax.Node) []occurrence {
	nodes := w.all(name)
	if len(nodes) == 0 {
		return nil
	}
	tree := scope.Tree()
	rank, ok := w.rank[tree]
	if !ok {
		return nil
	}
	bound := func(start int) int {
		return sort.Search(len(nodes), func(i int) bool {
			o := nodes[i]
			return o.file > rank || o.file == rank && tree.At(o.pos).Span().Start >= start
		})
	}
	span := scope.Span()
	first, end := bound(span.Start), bound(span.End)
	return nodes[first:end:end]
}

// inTree includes synthetic occurrences even at the end of a lexical scope.
func (w words) inTree(name string, tree *syntax.Tree) []occurrence {
	rank, ok := w.rank[tree]
	if !ok {
		return nil
	}
	nodes := w.all(name)
	start := sort.Search(len(nodes), func(i int) bool { return nodes[i].file >= rank })
	end := sort.Search(len(nodes), func(i int) bool { return nodes[i].file > rank })
	return nodes[start:end:end]
}
