package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// What a check assumes of a value of no known type.
const (
	NoMatcher  resolve.Assumes = "no matcher is passed here"
	NoFunction resolve.Assumes = "no function is passed here"
)

func taken(n syntax.Node, reason resolve.Assumes) resolve.Assumption {
	name := ""
	if n.Kind() == syntax.Name {
		name = n.Name()
	}
	return resolve.Assumption{Reason: reason, Name: name, At: n}
}

// rely notes what an answer assumes that the reading of a step uses.
func (r *reader) rely(assumed []resolve.Assumption) { r.relied = joined(r.relied, assumed) }

func (s *Step) rely(assumed []resolve.Assumption) { s.Assumed = joined(s.Assumed, assumed) }

func joined(list, more []resolve.Assumption) []resolve.Assumption {
	for _, a := range more {
		if !slices.Contains(list, a) {
			list = append(slices.Clip(list), a)
		}
	}
	return list
}

func (r *reader) constant(n syntax.Node) (resolve.Constant, bool) {
	k, ok := r.names.Constant(n)
	r.rely(k.Assumed)
	return k, ok
}

func (r *reader) kinds(n syntax.Node) []string {
	names, assumed := r.names.Kinds(n)
	r.rely(assumed)
	return names
}

// plain reports whether a value is known to be no matcher: it is made in place and
// has a type that shows it. What a function of the project gives or a parameter
// holds can be a matcher that has the type of the value it stands for, as Mockito's
// anyInt() is an int, and expect.any(Number) is taken for a number.
func (r *reader) plain(n syntax.Node, group string) bool {
	if !r.inPlace(n) {
		return false
	}
	// A type beside the members says what the object is, as in Go's Box{1}.
	named := n.Kind() == syntax.Collection && n.One(syntax.PartType).Valid()
	return !named && r.typeOf(n) != "" || len(r.kinds(n)) > 0 || r.data(n, group)
}

// simple reports whether a value has a type that no matcher declares.
func (r *reader) simple(n syntax.Node) bool { return r.typeOf(n) != "" || len(r.kinds(n)) > 0 }

// data reports whether a value is an object of a class of the project that only
// holds data and has no base outside it. With a function it could be a matcher, since some frameworks take
// any object that has the right one.
func (r *reader) data(n syntax.Node, group string) bool {
	id := r.names.Type(n)
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class || id.Decl.Attr(syntax.AttrForm) != "class" || id.Decl.One(syntax.PartUnderlying).Valid() {
		return false
	}
	classes, outside, assumed := r.names.Lineage(id.Decl)
	if len(outside) > 0 || r.set.Near(r.surface, group, id) {
		return false
	}
	for _, class := range classes {
		if slices.ContainsFunc(class.All(syntax.PartBases), func(b syntax.Node) bool { return r.set.Near(r.surface, group, r.names.Identity(b)) }) ||
			slices.ContainsFunc(r.names.Declares(class), func(d syntax.Node) bool { return d.Kind() == syntax.Function }) {
			return false
		}
	}
	r.rely(id.Assumed)
	r.rely(assumed)
	return true
}

// inPlace reports whether an expression makes its value itself. A call does so if
// it makes an object of a class of the project or a value of a built-in type. Any
// other function outside the project can give a matcher, whatever its type is.
func (r *reader) inPlace(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Conversion:
		v := n.One(syntax.PartValue)
		return !v.Valid() || r.inPlace(r.origin(v))
	case syntax.Call:
		id := r.names.Identity(n.One(syntax.PartCallee))
		switch id.Outcome {
		case resolve.Definite:
			return id.Decl.Kind() == syntax.Class
		case resolve.External:
			return len(r.kinds(n)) > 0 || r.names.Type(n).Outcome == resolve.Definite
		}
		return false
	case syntax.Name, syntax.Member:
		_, constant := r.names.Constant(n)
		return constant || r.class(n) || r.typeOf(n) == "callable"
	}
	return true
}
