package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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
	c.Accepts = runtimeTag(s, subject, operands)
	if c.Accepts != graph.UnknownDomain {
		s.Kind = frameworks.Type
	}
	return subject
}

// The object tag includes null and arrays. Only a known record grounds
// the object domain. A normalized number may be a BigInt.
func runtimeTag(s *checks.Step, subject *graph.Value, operands []*graph.Value) graph.TypeDomain {
	if subject == nil || typeOperand(s, operands) == nil {
		return graph.UnknownDomain
	}
	token := operands[0]
	tag, ok := token.StringValue()
	if !ok || token.Unknown || token.Kind != "text" {
		return graph.UnknownDomain
	}
	if tag == "object" {
		if !s.Negated && returnedLiteral(subject, "record") {
			return graph.ObjectDomain
		}
		return graph.UnknownDomain
	}
	if subject.Type == graph.NumberType || tag == "number" && !s.Negated {
		if op := subject.Origin; op != nil && len(op.Results) > 0 && op.Results[0] == subject {
			subject = op.Returned
		}
		if subject == nil || subject.NumberKind != graph.DefaultNumber {
			return graph.UnknownDomain
		}
	}
	switch tag {
	case "string":
		return graph.TextDomain
	case "boolean":
		return graph.BooleanDomain
	case "number":
		return graph.NumberDomain
	}
	return graph.UnknownDomain
}

func typeOperand(s *checks.Step, operands []*graph.Value) *checks.Operand {
	if len(operands) != 1 {
		return nil
	}
	var expected *checks.Operand
	for i := range s.Operands {
		o := &s.Operands[i]
		if o.Role == frameworks.AsMessage || o.Role == frameworks.AsHandle {
			continue
		}
		if o.Role != frameworks.AsExpected || o.Matcher != nil || expected != nil {
			return nil
		}
		expected = o
	}
	return expected
}

func returnedLiteral(subject *graph.Value, form string) bool {
	if subject == nil || subject.Unknown || subject.Killed || subject.Mutated {
		return false
	}
	op := subject.Origin
	if op == nil || op.Unknown || op.Summary == nil || !op.Summary.Complete || len(op.Results) == 0 || op.Results[0] != subject {
		return false
	}
	v := op.Returned
	return v != nil && !v.Unknown && !v.Mutated && !v.Killed && v.Kind == collectionKind && v.Name == form
}

// A project class can accept arbitrary instances. Only the resolved
// built-in at the actual operand can supply a domain.
func (w *knowledge) instanceDomain(s checks.Step, subject *graph.Value, operands []*graph.Value) graph.TypeDomain {
	expected := typeOperand(&s, operands)
	if s.Row.TypeMatch != "subtype" || expected == nil {
		return graph.UnknownDomain
	}
	token, n := operands[0], expected.Node
	if token == nil || token.Kind != "type" || token.Unknown || token.Mutated || token.Killed || !n.Valid() || n.Kind() != syntax.Name || token.Span != spanOf(n) {
		return graph.UnknownDomain
	}
	id := w.names.Identity(n)
	if id.Outcome != resolve.External || len(id.Assumed) != 0 || !slices.Contains(w.rules.ImportImplicit.Modules, id.Module) {
		return graph.UnknownDomain
	}
	kinds := w.rules.ValueTypes[id.FullName()]
	switch {
	case slices.Equal(kinds, []string{"pending"}):
		return graph.PendingDomain
	case slices.Equal(kinds, []string{"text"}):
		return graph.TextDomain
	case slices.Equal(kinds, []string{"bool"}):
		return graph.BooleanDomain
	case slices.Equal(kinds, []string{"integer", "bool"}):
		return graph.IntegerOrBoolDomain
	case slices.Contains(kinds, "float"):
		// Numeric promotion does not make integers instances of the floating type.
		return graph.FloatDomain
	case slices.Equal(kinds, []string{"list"}):
		return graph.ListDomain
	case slices.Equal(kinds, []string{"map"}) && returnedLiteral(subject, "map"):
		// A map constructor need not describe a plain record.
		return graph.ObjectDomain
	}
	return graph.UnknownDomain
}
