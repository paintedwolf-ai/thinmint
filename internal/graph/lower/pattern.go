package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A pattern uses the second reading of an argument. Its expression may
// describe a call even though matching never invokes that function.
func patternArgument(o checks.Operand) syntax.Node {
	if o.Node.Valid() {
		if a := o.Node.Parent(); a.Valid() && a.Kind() == syntax.Argument {
			return a
		}
	}
	return syntax.Node{}
}

// Only a plain literal pattern against another complete literal establishes
// equality here. A name may bind or refer to an existing constant.
func literalPattern(s checks.Step) (checks.Step, bool) {
	if s.Kind != frameworks.Variant || !s.Subject.Node.Valid() || s.Subject.Node.Kind() != syntax.Literal || len(s.Operands) == 0 || len(s.Unknown)+len(s.Gaps) != 0 {
		return s, false
	}
	o := s.Operands[0]
	if o.Role != frameworks.AsExpected || !o.Row.Pattern {
		return s, false
	}
	a := patternArgument(o)
	if !a.Valid() || a.One(syntax.PartTest).Valid() {
		return s, false
	}
	p := a.One(syntax.PartPattern)
	if !p.Valid() || p.Attr(syntax.AttrForm) != "value" {
		return s, false
	}
	v := p.One(syntax.PartValue)
	if !v.Valid() || v.Kind() != syntax.Literal {
		return s, false
	}
	x, y := s.Subject.Node.Literal(), v.Literal()
	if x.Type != y.Type || x.Number != y.Number || x.Form == "number" && x.Number != "integer" {
		return s, false
	}
	if _, known := compare("==", x, y); !known {
		return s, false
	}
	s.Kind = frameworks.Equal
	s.Operands = slices.Clone(s.Operands)
	s.Operands[0].Node = v
	s.Operands[0].Row.Pattern = false
	return s, true
}

func unresolvedPattern(s checks.Step) bool {
	return s.Kind == frameworks.Variant && slices.ContainsFunc(s.Operands, func(o checks.Operand) bool { return o.Row.Pattern })
}
