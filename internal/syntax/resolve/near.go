package resolve

import (
	"slices"
	"sort"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// writings holds what is known of the declarations of each name in a scope.
type writings struct{ known sync.Map }

type writingKey struct {
	of   *scope
	name string
}

// writing describes the declarations that a scope has of one name.
type writing struct {
	ds      []*decl
	inOrder bool   // each of them starts and ends after the one before
	sure    []bool // whether it takes effect wherever the code around it runs
	away    []int  // those that other functions give the name
}

func (r *writings) of(own *scope, name string, ds []*decl) *writing {
	key := writingKey{own, name}
	if got, ok := r.known.Load(key); ok && len(got.(*writing).ds) == len(ds) {
		return got.(*writing)
	}
	out := &writing{ds: ds, inOrder: true, sure: make([]bool, len(ds))}
	for i, d := range ds {
		if d.header || i > 0 && (d.from.Span().Start < ds[i-1].from.Span().Start || d.ends() < ds[i-1].ends()) {
			out.inOrder = false
			break
		}
		if d.elsewhere() {
			out.away = append(out.away, i)
		} else {
			out.sure[i] = !d.macro && !d.compares && !d.conditional(syntax.Node{})
		}
	}
	r.known.Store(key, out)
	return out
}

// near leaves out the declarations of a name that cannot matter at a place
// where declarations take effect in order: those before the last one that is
// sure to have run, and those behind the place that no loop brings back.
func (c *climb) near(s syntax.Node, own *scope, ds []*decl) []*decl {
	if len(ds) < 3 || c.ran || c.hidden || !c.file.ordered() || s.Kind() == syntax.Branch {
		return ds
	}
	r := c.file.writings.of(own, c.name, ds)
	if !r.inOrder {
		return ds
	}
	at := c.at.Span()
	from := sort.Search(len(ds), func(i int) bool { return ds[i].ends() > at.Start }) - 1
	for from >= 0 && !(r.sure[from] && c.file.holds(ds[from], c.role)) {
		from--
	}
	if from < 0 {
		return ds
	}
	end := at.End
	for n := c.at.Parent(); n.Valid() && n != s; n = n.Parent() {
		if n.Kind() == syntax.Loop {
			end = n.Span().End
		}
	}
	to := max(from+1, sort.Search(len(ds), func(i int) bool { return ds[i].from.Span().Start >= end }))
	var out []*decl
	for _, i := range r.away {
		if i < from {
			out = append(out, ds[i])
		}
	}
	out = append(out, ds[from:to]...)
	for _, i := range r.away {
		if i >= to {
			out = append(out, ds[i])
		}
	}
	return slices.Clip(out)
}
