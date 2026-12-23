package resolve

import (
	"math"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// step is one class of a lineage, or a base that is not in the tree.
type step struct {
	parts []part
	at    syntax.Node // where it is named
	base  Identity    // set if parts is empty
	depth int
}

// Lineage lists a class and the bases it inherits from, in the order members
// are looked up. outside holds the bases that are not in the tree, or that do
// not resolve.
func (p *Program) Lineage(class syntax.Node) (classes []syntax.Node, outside []Base) {
	for _, s := range p.query().lineage(class) {
		for _, one := range s.parts {
			classes = append(classes, one.node)
		}
		if len(s.parts) == 0 {
			outside = append(outside, Base{At: s.at, Identity: s.base})
		}
	}
	return classes, outside
}

// Declares lists the members of a class itself, including those that another
// declaration adds to it.
func (p *Program) Declares(class syntax.Node) []syntax.Node {
	q := p.query()
	parts := q.partsOf(class)
	var out []syntax.Node
	for _, a := range q.added(parts) {
		if a.kind == function {
			out = append(out, a.node)
		} else {
			parts = append(slices.Clone(parts), part{a.file, a.node})
		}
	}
	for _, one := range parts {
		own := one.file.scopes[one.node]
		if own == nil {
			continue
		}
		for name, ds := range own.names {
			for _, d := range ds {
				if d.name == name && d.kind != imported && !d.header {
					out = append(out, d.node)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b syntax.Node) int {
		if order := strings.Compare(a.Tree().Path(), b.Tree().Path()); order != 0 {
			return order
		}
		return a.Span().Start - b.Span().Start
	})
	return slices.Compact(out)
}

// open reports whether a class or namespace may be declared in several places.
func (f *file) open(n syntax.Node) bool {
	return n.Attr(syntax.AttrForm) == "namespace" || f.rules.ScopeFiles == language.Loaded && f.rules.MemberOpen == language.Yes
}

// partsOf lists every declaration of a class. Only an open class has several.
func (p *Program) partsOf(class syntax.Node) []part {
	f := p.fileOf(class)
	if f == nil {
		return nil
	}
	if f.shares() && f.open(class) {
		if s := p.top.find(f, f.fullOf(class)); s != nil {
			var out []part
			for _, p := range s.parts {
				if p.node.Kind() == syntax.Class {
					out = append(out, p)
				}
			}
			if slices.Contains(out, part{f, class}) {
				return out
			}
		}
	}
	return []part{{f, class}}
}

// lineage lists a class and its bases. A base that several share stands after
// all of them.
func (q *query) lineage(class syntax.Node) []step {
	if got, ok := q.lines.Load(class); ok {
		return got.([]step)
	}
	var steps []step
	busy := map[syntax.Node]bool{}
	var add func(syntax.Node, int)
	add = func(n syntax.Node, depth int) {
		parts := q.partsOf(n)
		if busy[n] || len(parts) == 0 {
			return
		}
		busy[n] = true
		defer delete(busy, n)
		steps = append(steps, step{parts: parts, at: n, depth: depth})
		for _, b := range q.bases(parts) {
			id := q.identity(b)
			if id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
				add(id.Decl, depth+1)
				continue
			}
			if id.Outcome == Definite {
				id = unknown("the base is a value")
			}
			steps = append(steps, step{at: b, base: id, depth: depth + 1})
		}
	}
	add(class, 0)
	steps = lastOnly(steps)
	if q.cycle == math.MaxInt {
		q.lines.Store(class, steps)
	}
	return steps
}

func lastOnly(steps []step) []step {
	var out []step
	for i, s := range steps {
		again := func(later step) bool { return len(later.parts) > 0 && later.parts[0] == s.parts[0] }
		if len(s.parts) == 0 || !slices.ContainsFunc(steps[i+1:], again) {
			out = append(out, s)
		}
	}
	return out
}

// bases lists the nodes that name the bases of a class, from all of its parts
// and from the declarations that add a base to it.
func (q *query) bases(parts []part) []syntax.Node {
	var out []syntax.Node
	take := func(n syntax.Node) {
		for _, b := range n.All(syntax.PartBases) {
			if b.Kind() == syntax.Argument {
				if b.Label() != "" {
					continue // an option of the class and no base
				}
				b = b.One(syntax.PartValue)
			}
			for b.Kind() == syntax.Index {
				b = b.One(syntax.PartObject)
			}
			out = append(out, b)
		}
	}
	for _, p := range parts {
		take(p.node)
	}
	for _, a := range q.added(parts) {
		if a.kind == class {
			take(a.node)
		}
	}
	return out
}

// search gives the members of the first class that has any which a file can
// see, and the bases before it that are not known. Where types are embedded, the depth decides.
func (q *query) search(steps []step, name string, r role, to *file) (ds []*decl, open []Base) {
	if len(steps) == 0 {
		return nil, nil
	}
	embedded := q.fileOf(steps[0].at).rules.MemberPromotes == language.Embedded
	depth := math.MaxInt
	if embedded {
		steps = slices.Clone(steps)
		slices.SortStableFunc(steps, func(a, b step) int { return a.depth - b.depth })
	}
	for _, s := range steps {
		if s.depth > depth {
			break
		}
		if len(s.parts) == 0 {
			open = append(open, Base{At: s.at, Identity: s.base})
			continue
		}
		if own := q.own(s.parts, name, r, to); len(own) > 0 {
			ds = append(ds, own...)
			if !embedded {
				break
			}
			depth = s.depth
		}
	}
	return ds, open
}
