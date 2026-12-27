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
		if subject.Unknown || subject.Mutated || subject.Killed {
			s.Kind = "condition"
			return subject
		}
		c.Comparison = subject
		subject = subject.Args[0]
		if s.Subject.Node.Valid() {
			s.Subject.Node = s.Subject.Node.One(syntax.PartOperands)
		}
		s.Compares = nil
	default:
		return subject
	}
	s.Negated = s.Negated != (s.Kind == frameworks.Nonidentity || s.Kind == frameworks.NotEqual)
	s.Kind = "condition"
	if runtimeTag(s, subject, operands) {
		s.Kind = frameworks.Type
	}
	return subject
}

// The object tag includes null and arrays. Only a known record grounds
// the object domain. A normalized number may be a BigInt.
func runtimeTag(s *checks.Step, subject *graph.Value, operands []*graph.Value) bool {
	if subject == nil || len(operands) != 1 || len(s.Operands) != 1 || s.Operands[0].Role != frameworks.AsExpected || s.Operands[0].Matcher != nil {
		return false
	}
	token := operands[0]
	tag, ok := token.StringValue()
	if !ok || token.Unknown || token.Kind != "text" {
		return false
	}
	switch tag {
	case "object":
		if s.Negated || subject.Unknown || subject.Killed || subject.Mutated {
			return false
		}
		op := subject.Origin
		if op == nil || op.Unknown || op.Summary == nil || !op.Summary.Complete || len(op.Results) == 0 || op.Results[0] != subject {
			return false
		}
		v := op.Returned
		return v != nil && !v.Unknown && !v.Mutated && !v.Killed && v.Kind == collectionKind && v.Name == "record"
	case "string", "boolean", "number":
	default:
		return false
	}
	if subject.Type != graph.NumberType && (tag != "number" || s.Negated) {
		return true
	}
	if op := subject.Origin; op != nil && len(op.Results) > 0 && op.Results[0] == subject {
		subject = op.Returned
	}
	return subject != nil && subject.NumberKind == graph.DefaultNumber
}
