package graph

// ShapeKind records distinctions that would otherwise be lost when
// lowering literals to collections and indexed accesses to expressions.
type ShapeKind uint8

const (
	unknownShape ShapeKind = iota
	SequenceLiteral
	RecordLiteral
	IndexAccess
)

func (s source) shape(n *node) ShapeKind {
	switch kind(n) {
	case "list":
		return SequenceLiteral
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
	case "dictionary", "object", "struct_expression":
		return RecordLiteral
	case "composite_literal":
		switch kind(field(n, "type")) {
		case "slice_type":
			return SequenceLiteral
		case "map_type", "struct_type":
			return RecordLiteral
		}
	case "index_expression", "subscript_expression", "subscript":
		return IndexAccess
	}
	return unknownShape
}
