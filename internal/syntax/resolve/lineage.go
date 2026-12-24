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
	for _, a := range q.added(parts, "") {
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
func (q *kinship) lineage(class syntax.Node) []step { return q.sided(class, false) }

// sided is the lineage of the objects of a class, or of the class itself where
// the two have different members.
func (q *kinship) sided(class syntax.Node, static bool) []step {
	f := q.fileOf(class)
	static = static && f != nil && f.rules.MemberStatic == language.Apart
	if got, ok := q.lines.Load(line{class, static}); ok {
		return got.([]step)
	}
	steps := aside(q.asker, func() []step { return q.climbed(class, static) })
	if q.closed() {
		q.lines.Store(line{class, static}, steps)
	}
	return steps
}

// climbed visits each class once, however many ways lead to it. Where types are
// embedded the shortest way counts, and elsewhere the last one.
func (q *kinship) climbed(class syntax.Node, static bool) []step {
	var steps []step
	seen := map[line]bool{}
	open := func(s step) (step, bool) {
		if s.parts = q.partsOf(s.at); len(s.parts) == 0 {
			return s, false
		}
		key := line{s.parts[0].node, s.static}
		known := seen[key]
		seen[key] = true
		return s, !known
	}
	start := step{at: class, static: static}
	if q.fileOf(class).rules.MemberPromotes == language.Embedded {
		for ways := []step{start}; len(ways) > 0; ways = ways[1:] {
			s, ok := ways[0], true
			if !s.outside() {
				if s, ok = open(s); ok {
					before, after := q.next(s)
					ways = append(slices.Clip(ways), append(before, after...)...)
				}
			}
			if ok {
				steps = append(steps, s)
			}
		}
		return steps
	}
	var climb func(step)
	climb = func(s step) { // from the end, so that the last way comes first
		if s.outside() {
			steps = append(steps, s)
			return
		}
		s, ok := open(s)
		if !ok {
			return
		}
		before, after := q.next(s)
		for _, one := range slices.Backward(after) {
			climb(one)
		}
		steps = append(steps, s)
		for _, one := range slices.Backward(before) {
			climb(one)
		}
	}
	climb(start)
	slices.Reverse(steps)
	return steps
}

// outside reports whether a step is a base that is not a class of the tree.
func (s step) outside() bool { return s.base.Outcome != Unknown || s.base.Reason != "" }

// next lists what a class takes its other members from: what comes before the
// class itself, and what comes after it.
func (q *kinship) next(s step) (before, after []step) {
	f, n := q.fileOf(s.at), s.at
	from := func(at syntax.Node, id Identity, static bool) step {
		if id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
			return step{at: id.Decl, depth: s.depth + 1, static: static, assumed: also(s.assumed, id.Assumed)}
		}
		return step{at: at, base: id, depth: s.depth + 1, assumed: s.assumed}
	}
	mixed := func(how language.Choice) (out []step) {
		for _, m := range mixes(s.parts, how) {
			if q.fileOf(m).isSelf(m) {
				out = append(out, step{at: n, depth: s.depth + 1, assumed: s.assumed})
			} else {
				out = append(out, from(m, q.identity(m), false))
			}
		}
		return out
	}
	if s.static {
		after = mixed(language.Class)
	} else {
		before, after = mixed(language.Before), mixed(language.After)
	}
	for _, b := range q.bases(s.parts) {
		id := q.identity(b)
		if id.Outcome == Definite && id.Decl.Kind() != syntax.Class {
			id = unknown("the base is a value")
		}
		after = append(after, from(b, id, s.static))
	}
	if f.reopens() && f.homeOf(n).Kind() == syntax.Module {
		if id, ok := q.implicit(f, n.Name()); ok { // a class of the language that the tree opens
			after = append(after, step{at: n, base: id, depth: s.depth + 1, assumed: s.assumed})
		}
	}
	return before, after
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

// bases lists the nodes that name the bases of a class, from all of its parts
// and from the declarations that add a base to it.
func (q *kinship) bases(parts []part) []syntax.Node {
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
	for _, a := range q.added(parts, "") {
		if a.kind == class {
			take(a.node)
		}
	}
	return out
}

// search gives the members of the first class that has any which a file can
// see, and the bases before it that are not known. Where types are embedded, the depth decides.
func (q *kinship) search(steps []step, name string, r role, to *file) (ds []*decl, open []Base) {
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
func (q *kinship) ownFields(steps []step, name string, r role, to *file) []*decl {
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

// asWritten reports whether a name of a class body means what the body gives
// it. The type of the class can make another object of a value, as that of an
// enumeration does. A base from outside the language can bring such a type.
func (q *kinship) asWritten(b Binding, d *decl) (assumed []Assumption, ok bool) {
	if !inBody(b, d) {
		return nil, true
	}
	f, stated := q.fileOf(b.Scope), d.typ.Valid()
	by := f.rules.Construct
	if by.Meta == "" {
		return nil, true
	}
	steps := q.lineage(b.Scope)
	if !stated && len(options(steps, by.Meta)) > 0 {
		return nil, false
	}
	for _, s := range steps {
		name := s.base.FullName()
		switch {
		case len(s.parts) > 0:
		case slices.Contains(by.Values, name):
			return nil, false
		case stated || inLibrary(f.rules, name):
		case s.base.Outcome == Unknown:
			return nil, false
		default:
			assumed = append(assumed, Assumption{Reason: BaseKeepsValues, Name: name, At: s.at})
		}
	}
	return assumed, true
}

// inBody reports whether a declaration of a member stands in the body of its
// class, and is no assignment to a member of an object.
func inBody(b Binding, d *decl) bool {
	return b.Scope.Kind() == syntax.Class && !(d.said.Valid() && d.said.Kind() == syntax.Member)
}

// asItself reports whether reading a name that a class body gives an object of
// a type gives this object, and not what a method of the object returns then.
func (q *kinship) asItself(of Identity) (assumed []Assumption, ok bool) {
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class {
		return nil, true
	}
	f := q.fileOf(of.Decl)
	rule := f.rules.MemberSelf
	if rule.Getter == "" {
		return nil, true
	}
	ds, open := q.search(q.lineage(of.Decl), rule.Getter, anySpace, f)
	if len(ds) > 0 {
		return nil, false
	}
	for _, base := range open {
		name := base.FullName()
		switch {
		case base.Outcome != External, slices.Contains(rule.Getters, name):
			return nil, false
		case !inLibrary(f.rules, name):
			assumed = append(assumed, Assumption{Reason: BaseLacks, Name: rule.Getter, At: base.At})
		}
	}
	return assumed, true
}

// inLibrary reports whether a full name belongs to a module of the standard
// library.
func inLibrary(rules *language.Rules, name string) bool {
	top, _, _ := strings.Cut(name, rules.NamePath.Separator)
	return slices.Contains(rules.ImportPath.Library.Modules, top)
}
