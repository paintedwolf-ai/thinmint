package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// readTypeTag gives a tag comparison its underlying subject. Keep the
// projection as evidence of how the check used that value.
func readTypeTag(c *graph.Check, s *checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	switch {
	case s.Subject.View == "type_tag":
		if s.Kind != frameworks.Equal && s.Kind != frameworks.NotEqual || len(s.Compares) != 0 {
			s.Kind = "condition"
			return subject
		}
	case s.Subject.View == "" && subject != nil && subject.Kind == expressionKind && subject.Name == string(syntax.OpTypeTag) && len(subject.Args) == 1:
		if s.Kind != frameworks.Identity && s.Kind != frameworks.Nonidentity || !slices.Equal(s.Compares, []frameworks.Comparison{"same_value"}) {
			return subject
		}
		c.Comparison = subject
		subject = subject.Args[0]
		s.Subject.Node = s.Subject.Node.One(syntax.PartOperands)
		s.Compares = nil
	default:
		return subject
	}
	s.Negated = s.Negated != (s.Kind == frameworks.Nonidentity || s.Kind == frameworks.NotEqual)
	s.Kind = "condition"
	// Only these tags denote a single replay kind. In particular, "object"
	// includes both null and arrays.
	if len(operands) == 1 && len(s.Operands) == 1 && s.Operands[0].Role == frameworks.AsExpected && s.Operands[0].Matcher == nil && operands[0] != nil && !operands[0].Unknown && operands[0].Kind == "text" {
		if tag, ok := operands[0].StringValue(); ok && (tag == "number" || tag == "string" || tag == "boolean") {
			s.Kind = frameworks.Type
		}
	}
	return subject
}
