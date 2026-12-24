package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// overloaded reads an operator that a class of the project defines for one of
// its operands. A method that only gives a value changes nothing that a test can
// notice. Any other makes the operator a call that is not resolved.
func (w operators) overloaded(n syntax.Node, op string, operands ...*graph.Value) {
	names, can := w.rules.OperatorUser[op]
	if !can {
		return
	}
	for _, v := range operands {
		of := w.classOf(v)
		if of == nil {
			continue
		}
		if len(names) == 0 || w.noticed(*of, op, names) {
			c := call{walker: w.walker, at: n}
			for _, x := range operands {
				c.arguments = append(c.arguments, argument{value: x})
			}
			c.unresolved("an operator that a class defines")
			return
		}
	}
}

// classOf is the type of an object of a class of the project, or nil.
func (w *state) classOf(v *graph.Value) *resolve.Identity {
	if v == nil {
		return nil
	}
	of := w.about[w.pointee(v)].instance
	if of == nil || of.Outcome != resolve.Definite || of.Decl.Kind() != syntax.Class {
		return nil
	}
	return of
}

// noticed says that one of the methods that an operator can run does more than
// give a value. What a base from outside defines is assumed to do no more.
func (w operators) noticed(of resolve.Identity, op string, names []string) bool {
	for _, name := range names {
		if id := w.Named(of, name); id.Outcome == resolve.Definite {
			if id.Decl.Kind() != syntax.Function || len(id.Decl.All(syntax.PartAnnotations)) > 0 || leavesTraces(&w.state, id.Decl) {
				return true
			}
		} else if len(id.Candidates) > 0 {
			return true
		}
	}
	if _, outside, _ := w.Lineage(of.Decl); len(outside) > 0 {
		if slices.ContainsFunc(outside, func(b resolve.Base) bool { return b.Outcome == resolve.Unknown }) {
			return true
		}
		w.relies.Add(resolve.Assumption{Reason: resolve.OperatorPlain, Name: op, At: outside[0].At})
	}
	return false
}

// leavesTraces says that a call of a function can do more than give a value.
func leavesTraces(w *state, fn syntax.Node) bool {
	s := w.summary(fn)
	return s.acts == yes || s.acts == perhaps && !w.production(fn) || s.throws || s.hides || len(s.changes) > 0 || len(s.writes) > 0
}

// accessors reads the members of objects that are code of a class.
type accessors struct{ *walker }

// accessor says that a member of an object of the project is code of its class,
// which runs when the member is read or written.
func (w accessors) accessor(n syntax.Node, object *graph.Value, part syntax.Part) (runs []syntax.Node) {
	of := w.classOf(object)
	if of == nil || n.Kind() != syntax.Member || w.rules.MemberAccessor == language.None {
		return nil
	}
	id := w.Member(*of, n)
	for _, d := range append(slices.Clone(id.Candidates), id.Decl) {
		switch {
		case !d.Valid():
		case d.Kind() == syntax.Function && len(d.All(syntax.PartAnnotations)) > 0:
			runs = append(runs, d)
		case d.Kind() == syntax.Field && d.One(part).Valid():
			runs = append(runs, d.One(part))
		}
	}
	return runs
}

// reads gives the value of a member that is read by code of the project which
// does more than give it.
func (w accessors) reads(n syntax.Node, object *graph.Value) *graph.Value {
	if !slices.ContainsFunc(w.accessor(n, object, syntax.PartGetter), func(fn syntax.Node) bool { return leavesTraces(&w.state, fn) }) {
		return nil
	}
	return call{walker: w.walker, at: n, arguments: []argument{{value: object}}}.unresolved("a member that code of its class gives")
}
