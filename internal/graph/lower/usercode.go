package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// overloaded reads an operator that a class of the project defines for one of
// its operands. A method that only gives a value changes nothing that a test can
// notice. Any other makes the operator a call that is not resolved.
func (w *walker) overloaded(n syntax.Node, op string, operands ...*graph.Value) {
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
			c := call{walker: w, at: n}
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
func (w *walker) noticed(of resolve.Identity, op string, names []string) bool {
	for _, name := range names {
		if id := w.Named(of, name); id.Outcome == resolve.Definite {
			if id.Decl.Kind() != syntax.Function || len(id.Decl.All(syntax.PartAnnotations)) > 0 || w.leavesTraces(id.Decl) {
				return true
			}
		} else if len(id.Candidates) > 0 {
			return true
		}
	}
	if _, outside, _ := w.Lineage(of.Decl); len(outside) > 0 {
		w.relies.add(resolve.Assumption{Reason: resolve.OperatorPlain, Name: op, At: outside[0].At})
	}
	return false
}

// leavesTraces says that a call of a function can do more than give a value or
// fail.
func (w *walker) leavesTraces(fn syntax.Node) bool {
	s := w.summary(fn)
	return s.acts == yes || s.acts == perhaps && !w.production(fn) || s.hides || len(s.changes) > 0 || len(s.writes) > 0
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
	if !slices.ContainsFunc(w.accessor(n, object, syntax.PartGetter), w.leavesTraces) {
		return nil
	}
	return call{walker: w.walker, at: n, arguments: []argument{{value: object}}}.unresolved("a member that code of its class gives")
}

// methodsOf names what a call that a row describes runs on its arguments, as the
// language rules name it, or nothing.
func methodsOf(row *frameworks.CheckRow) string {
	switch {
	case row.Effect == "size", row.Effect == "text":
		return row.Effect
	case row.Effect == "quantifier", row.Iterates != "" && row.Iterates != "numbers":
		return "iterate"
	case row.Effect == "comparison" && row.Kind == "equal":
		return "eq"
	case row.Effect == "comparison" && row.Kind == "contains":
		return "in"
	}
	return ""
}

// mayRunMethods says that a call that a row describes may run code of the
// project: a type can define what it does, and one of the arguments is not known
// to be of the language itself.
func (r *reading) mayRunMethods(s checks.Step, arguments []*graph.Value) bool {
	if len(r.rules.OperatorUser) == 0 && s.Row.Effect != "text" { // a text can come from a method in any language
		return false
	}
	deep := s.Row.Effect == "text" || s.Row.Effect == "quantifier" || s.Row.Effect == "comparison"
	fits := func(*graph.Value) bool { return true }
	switch {
	case s.Row.Iterates == "numbers":
		fits = func(v *graph.Value) bool { return v.Type == "number" }
	case methodsOf(s.Row) == "":
		return false
	case s.Row.Effect == "size":
		fits = func(v *graph.Value) bool { return v.Type != "number" && v.Type != "bool" }
	}
	return slices.ContainsFunc(arguments, func(v *graph.Value) bool {
		v = r.pointee(v)
		return !fits(v) || !r.ofItself(v, deep, map[*graph.Value]bool{})
	})
}

// ofItself says that a value has a type of the language itself, and if deep
// also what it holds.
func (w *state) ofItself(v *graph.Value, deep bool, seen map[*graph.Value]bool) bool {
	if v == nil {
		return false
	}
	if seen[v] {
		return true // or the answer is no already
	}
	seen[v] = true
	all := func(of []*graph.Value) bool {
		return !slices.ContainsFunc(of, func(x *graph.Value) bool { return !w.ofItself(w.pointee(x), deep, seen) })
	}
	switch {
	case w.about[v].literal != nil, slices.Contains([]string{"text", "number", "bool"}, v.Type):
		return true
	case v.Kind == joinKind:
		return len(v.Deps) > 0 && all(v.Deps)
	case v.Kind == comprehensionKind:
		return len(v.Args) == 2 && v.Args[0] != nil && w.ofItself(w.pointee(v.Args[0]), false, seen) && (!deep || all(v.Args[1:]))
	case v.Kind == collectionKind:
		return !deep || !v.Unknown && all(v.Args)
	case v.Kind == pairKind || v.Kind == spreadKind:
		return all(v.Args)
	case w.about[v].sized != nil:
		return !deep // a list that has changed
	}
	return false
}
