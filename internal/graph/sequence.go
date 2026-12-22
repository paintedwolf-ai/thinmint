package graph

// ShapeKind records distinctions that would otherwise be lost when
// lowering literals to collections and indexed accesses to expressions.
type ShapeKind uint8

const (
	unknownShape ShapeKind = iota
	SequenceLiteral
	MappingLiteral
	IndexAccess
	sharedReference
)

func (s source) shape(n *node) ShapeKind {
	switch kind(n) {
	case "reference_expression":
		if s.adapter.hasSharedRef && n.NamedChildCount() == 1 {
			return sharedReference
		}
	case "list":
		return SequenceLiteral
	case "dictionary", "hash":
		return MappingLiteral
	case "array_expression":
		if field(n, "length") == nil {
			return SequenceLiteral
		}
	case "array":
		// Elisions insert missing positions into the sequence.
		comma := true
		for i := uint(0); i < n.ChildCount(); i++ {
			switch kind(n.Child(i)) {
			case "[", "]", "comment":
			case ",":
				if comma {
					return unknownShape
				}
				comma = true
			default:
				comma = false
			}
		}
		return SequenceLiteral
	case "composite_literal":
		if kind(field(n, "type")) == "slice_type" {
			return SequenceLiteral
		}
	case "index_expression", "subscript_expression", "subscript":
		return IndexAccess
	}
	return unknownShape
}

// SharedReferenceTarget projects one layer of proven shared borrow (&x) to its
// referent (for example, &&x projects to &x) while leaving mutable borrows and
// non-references unchanged.
func SharedReferenceTarget(v *Value) *Value {
	if v != nil && v.ShapeKind == sharedReference && len(v.Args) == 1 {
		return v.Args[0]
	}
	return v
}

// MembershipOperands normalizes the direction of a positive membership
// check. A borrowed value in Rust still denotes the checked result.
func MembershipOperands(c *Check) (container, item *Value) {
	switch {
	case c.Kind == "contains" && len(c.Operands) == 2:
		container, item = c.Operands[0], c.Operands[1]
	case c.Kind == "truthy" && len(c.Operands) == 1:
		op := c.Operands[0].Origin
		if op != nil && op.standardContains && len(op.Arguments) == 2 {
			container, item = op.Arguments[0], op.Arguments[1]
		}
	}
	item = SharedReferenceTarget(item)
	return
}

// A dynamic source need not be nonempty. This only rules out bounds
// that cannot exercise two inputs even in principle.
func (l *Loop) MayRepeat() bool {
	if len(l.Element.Deps) != 1 {
		return false
	}
	n := iterations(l.Element.Deps[0])
	return n != once && n != empty
}
