package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// thrown is a statement of a function that throws out of it.
type thrown struct {
	at syntax.Node
	is resolve.Identity // what it throws, if the source names it
}

// throwing lists the statements that throw out of a function. What stands in a
// try, or after a statement that always leaves, is left out.
func (b *summarizer) throwing(n syntax.Node) (out []thrown, leaves bool) {
	switch n.Kind() {
	case syntax.Lambda, syntax.Function, syntax.Class, syntax.Try:
		return nil, false
	case syntax.Exit:
		if n.Attr(syntax.AttrForm) != byThrow {
			return nil, true
		}
		return []thrown{{n, b.named(n.One(syntax.PartValue))}}, true
	case syntax.Call:
		if e, ok := b.Read(b.runners, nil, n); ok && len(e.Steps) == 1 && e.Steps[0].Row.Effect == "failure" && e.Steps[0].Row.Failure == "throw" {
			return []thrown{{at: n}}, true
		}
	}
	sequence := n.Kind() == syntax.Block
	for _, c := range n.Children() {
		inner, left := b.throwing(c)
		out = append(out, inner...)
		if sequence && left {
			return out, true
		}
	}
	return out, false
}

// named is the type that a statement throws. One that is given to the function
// is not known.
func (b *summarizer) named(source syntax.Node) resolve.Identity {
	if !source.Valid() {
		return resolve.Identity{}
	}
	if source.Kind() == syntax.Call {
		source = source.One(syntax.PartCallee)
	}
	return typed(b.Identity(source))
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
			what.types = append(what.types, t.is)
		}
	}
	what.unknown = what.unknown || s.others
	c.leave(leaving{by: byThrow, failure: what}, c.at)
}

func (c call) throwsAt(op *graph.Operation, s *summary) {
	for _, t := range s.thrown {
		op.FailureExits = append(op.FailureExits, c.span(t.at))
		if t.is.Outcome != resolve.Unknown {
			op.FailureTypes = append(op.FailureTypes, typeNamed(t.is, t.at))
		}
	}
}
