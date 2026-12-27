package resolve

import (
	"cmp"
	"slices"
	"sort"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Positions use the program's file order so occurrence lists contain no pointers.
type occurrence struct {
	file uint32
	pos  syntax.Position
}

type words struct {
	order []*file
	rank  map[*syntax.Tree]uint32
	all   map[string][]occurrence
	taken map[string][]occurrence // addresses of names or their parts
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
	// Count first to avoid holding per-file lists while building the global ones.
	count := map[string]int{}
	for name := range p.occurrences {
		count[name]++
	}
	w := words{
		order: p.order,
		rank:  make(map[*syntax.Tree]uint32, len(p.order)),
		all:   make(map[string][]occurrence, len(count)),
		taken: map[string][]occurrence{},
	}
	for i, f := range p.order {
		w.rank[f.tree] = uint32(i)
	}
	for name, total := range count {
		w.all[name] = make([]occurrence, 0, total)
	}
	for name, o := range p.occurrences {
		w.all[name] = append(w.all[name], o)
	}
	for name, list := range w.all {
		w.arrange(name, list)
	}
	return w
}

func (w words) arrange(name string, list []occurrence) {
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
		for _, o := range run {
			if pointed(w.node(o)) {
				w.taken[name] = append(w.taken[name], o)
			}
		}
		list = list[end:]
	}
}

// that lists the occurrences that may write a binding.
func (w words) that(b Binding) []occurrence {
	if !local(b) {
		return w.all[b.Name]
	}
	return w.within(b.Name, b.Scope)
}

func (w words) within(name string, scope syntax.Node) []occurrence {
	nodes := w.all[name]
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
