package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// thrown is a statement of a function that throws out of it.
type thrown struct {
	at     syntax.Node
	is     resolve.Identity // what it throws, if the source names it
	name   string           // what a table row throws, if named
	chosen bool             // it may be a type below that one
}

// throwing lists the statements that throw out of a function. What stands in a
// try, or after a statement that always leaves, is left out.
func (b *summarizer) throwing(n syntax.Node) (out []thrown, leaves bool) {
	switch n.Kind() {
	case syntax.Lambda, syntax.Function, syntax.Class, syntax.Try:
		return nil, false
	case syntax.Arm:
		if val, ok := b.immutableBool(n.One(syntax.PartTest)); ok && !val {
			return nil, false
		}
	case syntax.Exit:
		if n.Attr(syntax.AttrForm) != byThrow {
			return nil, true
		}
		is, chosen := b.named(n.One(syntax.PartValue))
		return []thrown{{at: n, is: is, chosen: chosen}}, true
	case syntax.Call:
		if e, ok := b.Read(b.runners, nil, n); ok && len(e.Steps) == 1 && e.Steps[0].Row.Failure == "throw" {
			step := e.Steps[0]
			if step.Row.Effect == "failure" {
				return []thrown{{at: n, name: step.Row.Throws}}, true
			}
			if step.Row.Effect == "check" && step.Row.Evaluated != "compile" {
				if holds, known := b.constantCheck(step); known && !holds {
					return []thrown{{at: n, name: step.Row.Throws}}, true
				}
			}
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

// immutableBool reports whether test is a boolean literal or resolves to a
// language-enforced immutable constant boolean (excluding mutable or assumed
// bindings).
func (b *summarizer) immutableBool(test syntax.Node) (val, ok bool) {
	if !test.Valid() {
		return false, false
	}
	if test.Kind() == syntax.Literal {
		l := test.Literal()
		if !l.Complete || l.Form != "bool" {
			return false, false
		}
		return l.Value == "true", true
	}
	if test.Kind() != syntax.Name && test.Kind() != syntax.Member {
		return false, false
	}
	id := b.Identity(test)
	if id.Outcome != resolve.Definite || len(id.Writes) > 0 || !isImmutableDecl(id.Decl) {
		return false, false
	}
	c, ok := b.Constant(test)
	if !ok || len(c.Assumed) > 0 || !c.Literal.Complete || c.Literal.Form != "bool" {
		return false, false
	}
	return c.Literal.Value == "true", true
}

func isImmutableDecl(decl syntax.Node) bool {
	if !decl.Valid() {
		return false
	}
	if decl.Kind() == syntax.Binding && decl.Has(syntax.IsConstant) {
		return true
	}
	if in := decl.Parent(); in.Valid() && in.Kind() == syntax.Binding && in.Has(syntax.IsConstant) {
		return true
	}
	return decl.Has(syntax.IsConst) && decl.Has(syntax.IsStatic)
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
		switch {
		case t.name != "":
			what.names = append(what.names, t.name)
		case t.is.Outcome == resolve.Unknown:
			what.unknown = true
		default:
			what.types, what.chosen = append(what.types, t.is), what.chosen || t.chosen
		}
	}
	what.unknown = what.unknown || s.others
	c.leave(leaving{by: byThrow, failure: what}, c.at)
}

// Every call described by the same summary shares this immutable evidence.
type failureEvidence struct {
	sites []graph.Span
	types []string
}

func failuresOf(all []thrown) *failureEvidence {
	if len(all) == 0 {
		return nil
	}
	e := &failureEvidence{sites: make([]graph.Span, len(all))}
	for i, t := range all {
		e.sites[i] = spanOf(t.at)
		if t.name != "" {
			e.types = append(e.types, t.name)
		} else if t.is.Outcome != resolve.Unknown && !t.chosen {
			e.types = append(e.types, typeNamed(t.is, t.at))
		}
	}
	e.types = slices.Clip(e.types)
	return e
}
