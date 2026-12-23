package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// ring is a group of files each of which gets the names of all others through
// wildcard imports. What they give for a name is found for all of them at once:
// asked one by one, each would follow every import again.
type ring struct {
	files  []*file // by path
	place  map[*file]int
	takers [][]int        // for each file those that import all its names, the last by path first
	inside map[*decl]bool // the imports that stay in the ring
}

// inRing asks what the files of a ring give for a name.
type inRing struct {
	*ring
	name string
	role role
}

// ringOf is the ring that a file is a part of, or nil.
func (q *importing) ringOf(f *file) *ring {
	if q.rings == nil || !circles(f) {
		return nil
	}
	if q.tracing {
		q.rely(-1) // the rings are not known yet
		return nil
	}
	return q.rings()[f]
}

// circles reports whether a file gives the same for a name to all that import
// it, and can have the name from a wildcard import.
func circles(f *file) bool {
	own := f.scopes[f.root]
	return f.rules.ImportPath.By == language.Package && f.rules.ImportConflict.Function != language.Overloads && own != nil && len(own.wilds) > 0
}

// together finds what every file of a ring gives for a name. It starts at those
// that can have it without the others, and follows the imports from there. So
// most files find it in the first import that they ask, and a name that no file
// can have by itself is absent from all. A file that only may have it comes after
// those that get it from one that does, or they would take it to supply it too.
func (q *importing) together(g *ring, f *file, name string, r role) Identity {
	key := inRing{g, name, r}
	before := func() []Identity {
		out := make([]Identity, len(g.files))
		for i, f := range g.files {
			out[i] = q.before(f, name)
		}
		return out
	}
	ids := q.joint(key, before, func() []Identity {
		starts := map[standing][]int{}
		for i, f := range g.files {
			if s := q.standsFor(g, f, name, r); s != lacks {
				starts[s] = append(starts[s], i)
			}
		}
		if _, led := q.guess[key]; !led && len(starts) == 0 {
			return []Identity{unknown(absent)}
		}
		q.guessed(key, before)
		for _, i := range g.from(starts[has], starts[takes], starts[hides]) {
			q.improve(key, i, q.foundIn(g.files[i], name, r, g.files[i].root))
		}
		return slices.Clone(q.guess[key])
	})
	return ids[min(g.place[f], len(ids)-1)]
}

// standing is what a file of a ring has to do with a name without the others.
type standing uint8

const (
	lacks standing = iota
	has
	takes // an import from outside the ring may supply it
	hides // the file may have it in a way that is not known
)

func (q *importing) standsFor(g *ring, f *file, name string, r role) standing {
	own := f.scopes[f.root]
	if len(own.of(f, name)) > 0 || q.submodule(f, name).Reason != absent {
		return has
	}
	out := lacks
	if len(f.tree.Losses()) > 0 || f.dynamic(f.root) {
		out = hides
	}
	for _, w := range own.wilds {
		if g.inside[w] {
			continue
		}
		switch s, sure := q.supply(f, w, name, r); {
		case s.has:
			return has
		case !sure:
			out = takes
		}
	}
	return out
}

// from lists files, each group with all that take their names from one that is
// listed, before the next group.
func (g *ring) from(groups ...[]int) (order []int) {
	seen := make([]bool, len(g.files))
	next := 0
	for _, group := range groups {
		for _, i := range group {
			if !seen[i] {
				seen[i] = true
				order = append(order, i)
			}
		}
		for ; next < len(order) && len(order) < len(g.files); next++ {
			for _, i := range g.takers[order[next]] {
				if !seen[i] {
					seen[i] = true
					order = append(order, i)
				}
			}
		}
	}
	return order
}

// listRings finds the files that take all names of each other.
func (p *Program) listRings() map[*file]*ring {
	q := p.query()
	q.tracing = true
	brings := map[*file][]*file{} // for each wildcard import of a file what it leads to, or nil
	for _, f := range p.order {
		if !circles(f) {
			continue
		}
		for _, w := range f.scopes[f.root].wilds {
			var to *file
			if of := q.importing.imports(f, w.from); of.Outcome == Definite && of.Decl.Kind() == syntax.Module && of.space == nil {
				to = p.fileOf(of.Decl)
			}
			brings[f] = append(brings[f], to)
		}
	}
	place := map[*file]int{}
	for i, f := range p.order {
		place[f] = i
	}
	out := map[*file]*ring{}
	for _, files := range groups(p.order, brings) {
		if len(files) == 1 {
			continue
		}
		slices.SortFunc(files, func(a, b *file) int { return place[a] - place[b] })
		g := &ring{files: files, place: map[*file]int{}, takers: make([][]int, len(files)), inside: map[*decl]bool{}}
		for i, f := range files {
			g.place[f], out[f] = i, g
		}
		for i, f := range slices.Backward(files) {
			for nth, to := range brings[f] {
				if at, ok := g.place[to]; ok {
					g.inside[f.scopes[f.root].wilds[nth]] = true
					g.takers[at] = append(g.takers[at], i)
				}
			}
		}
	}
	return out
}

// groups divides files so that all in a group lead to each other.
func groups(files []*file, to map[*file][]*file) (out [][]*file) {
	number, low, done := map[*file]int{}, map[*file]int{}, map[*file]bool{}
	var open []*file
	var visit func(*file)
	visit = func(f *file) {
		number[f] = len(number) + 1
		low[f] = number[f]
		at := len(open)
		open = append(open, f)
		for _, other := range to[f] {
			switch {
			case other == nil || done[other]:
			case number[other] == 0:
				visit(other)
				low[f] = min(low[f], low[other])
			default:
				low[f] = min(low[f], number[other])
			}
		}
		if low[f] == number[f] {
			for _, one := range open[at:] {
				done[one] = true
			}
			out = append(out, slices.Clone(open[at:]))
			open = open[:at]
		}
	}
	for _, f := range files {
		if number[f] == 0 {
			visit(f)
		}
	}
	return out
}
