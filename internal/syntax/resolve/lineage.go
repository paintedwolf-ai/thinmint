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
	parts   []part
	at      syntax.Node  // where it is named
	base    Identity     // set if parts is empty
	assumed []Assumption // that the class inherits from it at all
	depth   int
	// static says that the step gives the members of the class itself, where an
	// object does not have them.
	static bool
}

// line is a class as its objects have it, or as it is itself.
type line struct {
	class  syntax.Node
	static bool
}

// Lineage lists a class and the bases it inherits from, in the order members
// are looked up. outside holds the bases that are not in the tree, or that do
// not resolve.
func (p *Program) Lineage(class syntax.Node) (classes []syntax.Node, outside []Base, assumed []Assumption) {
	for _, s := range p.query().lineage(class) {
		assumed = also(assumed, s.assumed)
		for _, one := range s.parts {
			classes = append(classes, one.node)
		}
		if len(s.parts) == 0 {
			outside = append(outside, Base{At: s.at, Identity: s.base})
		}
	}
	return classes, outside, assumed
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
		if s := p.top.find(f.fullOf(class)); s != nil {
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
func (q *query) lineage(class syntax.Node) []step { return q.sided(class, false) }

// sided is the lineage of the objects of a class, or of the class itself where
// the two have different members.
func (q *query) sided(class syntax.Node, static bool) []step {
	f := q.fileOf(class)
	static = static && f != nil && f.rules.MemberStatic == language.Apart
	if got, ok := q.lines.Load(line{class, static}); ok {
		return got.([]step)
	}
	steps := aside(q, func() []step { return q.climbed(class, static) })
	if q.closed() {
		q.lines.Store(line{class, static}, steps)
	}
	return steps
}

func (q *query) climbed(class syntax.Node, static bool) []step {
	var steps []step
	busy := map[line]bool{}
	var add func(syntax.Node, bool, int, []Assumption)
	add = func(n syntax.Node, static bool, depth int, assumed []Assumption) {
		parts := q.partsOf(n)
		key := line{n, static}
		if busy[key] || len(parts) == 0 {
			return
		}
		busy[key] = true
		defer delete(busy, key)
		mixed := func(how language.Choice) {
			for _, m := range mixes(parts, how) {
				if q.fileOf(m).isSelf(m) {
					add(n, false, depth+1, assumed)
				} else if id := q.identity(m); id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
					add(id.Decl, false, depth+1, also(assumed, id.Assumed))
				} else {
					steps = append(steps, step{at: m, base: id, depth: depth + 1, assumed: assumed})
				}
			}
		}
		if !static {
			mixed(language.Before)
		}
		steps = append(steps, step{parts: parts, at: n, depth: depth, static: static, assumed: assumed})
		if static {
			mixed(language.Class)
		} else {
			mixed(language.After)
		}
		for _, b := range q.bases(parts) {
			id := q.identity(b)
			if id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
				add(id.Decl, static, depth+1, also(assumed, id.Assumed))
				continue
			}
			if id.Outcome == Definite {
				id = unknown("the base is a value")
			}
			steps = append(steps, step{at: b, base: id, depth: depth + 1, assumed: assumed})
		}
		if q.fileOf(n).reopens() && q.fileOf(n).homeOf(n).Kind() == syntax.Module {
			if id, ok := q.implicit(q.fileOf(n), n.Name()); ok { // a class of the language that the tree opens
				steps = append(steps, step{at: n, base: id, depth: depth + 1, assumed: assumed})
			}
		}
	}
	add(class, static, 0, nil)
	return lastOnly(steps)
}

// leaning lists what a lineage assumes as far as the class that has a declaration.
func leaning(steps []step, home syntax.Node) (out []Assumption) {
	for _, s := range steps {
		out = also(out, s.assumed)
		if s.has(home) {
			break
		}
	}
	return out
}

func lastOnly(steps []step) []step {
	var out []step
	for i, s := range steps {
		again := func(later step) bool {
			return len(later.parts) > 0 && later.parts[0] == s.parts[0] && later.static == s.static
		}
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
	if ds := q.ownFields(steps, name, r, to); len(ds) > 0 {
		return ds, nil
	}
	for _, s := range steps {
		if s.depth > depth {
			break
		}
		if len(s.parts) == 0 {
			open = append(open, Base{At: s.at, Identity: s.base})
			continue
		}
		own := q.own(s.parts, name, r, to)
		if q.fileOf(s.at).rules.MemberStatic == language.Apart {
			own = slices.DeleteFunc(own, func(d *decl) bool {
				space := d.home.Valid() && d.home.Attr(syntax.AttrForm) == "namespace" // no object is made of it
				return !space && q.fileOf(d.node).static(d) != s.static
			})
		}
		if len(own) > 0 {
			ds = append(ds, own...)
			if !embedded {
				break
			}
			depth = s.depth
		}
		for _, p := range s.parts {
			if at := slices.IndexFunc(p.node.All(syntax.PartMembers), func(m syntax.Node) bool { return m.Kind() == syntax.Opaque }); at >= 0 {
				open = append(open, Base{At: p.node.All(syntax.PartMembers)[at], Identity: unknown("a part of the class is not modeled")})
			}
		}
	}
	return ds, open
}

// ownFields lists the fields that an object has itself. Where objects and
// classes have their members apart, those win over every method, also over one
// of a class further down.
func (q *query) ownFields(steps []step, name string, r role, to *file) []*decl {
	if q.fileOf(steps[0].at).rules.MemberStatic != language.Apart || steps[0].static {
		return nil
	}
	for i, s := range steps {
		if len(s.parts) == 0 {
			return nil // it can have a field too, and is asked in its turn
		}
		own := slices.DeleteFunc(q.own(s.parts, name, r, to), func(d *decl) bool {
			return d.kind != field || d.from.Kind() != syntax.Field || q.fileOf(d.node).static(d)
		})
		if len(own) > 0 && i > 0 {
			return own
		}
	}
	return nil
}
