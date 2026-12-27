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

func (w *state) normalizePattern(s checks.Step) (checks.Step, bool) {
	if s.Kind != frameworks.Variant || !s.Subject.Node.Valid() || len(s.Operands) == 0 || len(s.Unknown)+len(s.Gaps) != 0 {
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
	if w.presencePattern(p) {
		s.Kind = frameworks.Present
		s.Operands = s.Operands[1:]
		return s, true
	}
	// A literal comparison needs two complete literals. A name may bind.
	if !p.Valid() || p.Attr(syntax.AttrForm) != "value" || s.Subject.Node.Kind() != syntax.Literal {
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

// Matching a constructor alone observes presence. Payload restrictions
// and guards may be the only checks on the contents.
func (w *state) presencePattern(p syntax.Node) bool {
	if !p.Valid() || p.Attr(syntax.AttrForm) != "type" || w.rules.PatternPresent == "" {
		return false
	}
	parts := p.All(syntax.PartParts)
	if len(parts) != 1 || parts[0].Attr(syntax.AttrForm) != "any" {
		return false
	}
	id, ok := outside(w.Lowerer, p.One(syntax.PartType))
	return ok && len(id.Assumed) == 0 && id.FullName() == w.rules.PatternPresent
}

func unresolvedPattern(s checks.Step) bool {
	return s.Kind == frameworks.Variant && slices.ContainsFunc(s.Operands, func(o checks.Operand) bool { return o.Row.Pattern })
}
