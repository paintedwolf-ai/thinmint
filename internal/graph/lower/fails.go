package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// thrown is a statement of a function that throws out of it.
type thrown struct {
	at          syntax.Node
	is          resolve.Identity // what it throws, if the source names it
	chosen      bool             // it may be a type below that one
	conditional bool             // inside a branch or loop; feasibility depends on call inputs
}

// throwing lists the statements that throw out of a function. What stands in a
// try, or after a statement that always leaves, is left out.
func (b *summarizer) throwing(n syntax.Node, cond bool) (out []thrown, leaves bool) {
	switch n.Kind() {
	case syntax.Lambda, syntax.Function, syntax.Class, syntax.Try:
		return nil, false
	case syntax.Arm:
		if test := n.One(syntax.PartTest); test.Valid() {
			if c, ok := b.Constant(test); ok && c.Literal.Complete && c.Literal.Form == "bool" && c.Literal.Value == "false" {
				return nil, false
			}
		}
		cond = true
	case syntax.Choice, syntax.Loop:
		cond = true
	case syntax.Exit:
		if n.Attr(syntax.AttrForm) != byThrow {
			return nil, true
		}
		is, chosen := b.named(n.One(syntax.PartValue))
		return []thrown{{n, is, chosen, cond}}, true
	case syntax.Call:
		if e, ok := b.Read(b.runners, nil, n); ok && len(e.Steps) == 1 && e.Steps[0].Row.Effect == "failure" && e.Steps[0].Row.Failure == "throw" {
			return []thrown{{at: n, conditional: cond}}, true
		}
	}
	sequence := n.Kind() == syntax.Block
	for _, c := range n.Children() {
		inner, left := b.throwing(c, cond)
		out = append(out, inner...)
		if sequence && left {
			return out, true
		}
	}
	return out, false
}

// named is the type that a statement throws. One that is given to the function
// is not known.
func (b *summarizer) named(source syntax.Node) (is resolve.Identity, chosen bool) {
	if !source.Valid() {
		return resolve.Identity{}, false
	}
	var arguments []syntax.Node
	if source.Kind() == syntax.Call {
		source, arguments = source.One(syntax.PartCallee), source.All(syntax.PartArguments)
	}
	is = typed(b.Identity(source))
	return is, kinds{names: b, rules: b.rules}.makes(is, arguments).chosen
}

// ends says that nothing in the code of a function leaves it but a statement
// that throws.
func ends(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Lambda, syntax.Function, syntax.Class:
		return true
	case syntax.Opaque, syntax.Loss, syntax.Yield, syntax.Defer:
		return false
	case syntax.Exit:
		if n.Attr(syntax.AttrForm) != byThrow {
			return false
		}
	}
	return !slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return !ends(c) })
}

// gaveUp is how a call of a function that is not entered ends without a result.
// Nothing comes after one that always throws.
func (c call) gaveUp(s *summary) {
	if !s.never || c.replaced {
		c.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, c.at, nil)
		return
	}
	var what failure
	for _, t := range s.thrown {
		if t.is.Outcome == resolve.Unknown {
			what.unknown = true
		} else {
			what.types, what.chosen = append(what.types, t.is), what.chosen || t.chosen
		}
	}
	what.unknown = what.unknown || s.others
	c.leave(leaving{by: byThrow, failure: what}, c.at)
}

func (c call) throwsAt(op *graph.Operation, s *summary) {
	for _, t := range s.thrown {
		op.FailureExits = append(op.FailureExits, c.span(t.at))
		if !t.conditional && t.is.Outcome != resolve.Unknown && !t.chosen {
			op.FailureTypes = append(op.FailureTypes, typeNamed(t.is, t.at))
		}
	}
}
