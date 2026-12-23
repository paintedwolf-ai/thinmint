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

// MayRepeat reports whether a loop's element source is not statically bounded
// to zero or one iteration.
func (l *Loop) MayRepeat() bool {
	if len(l.Element.Deps) != 1 {
		return false
	}
	n := iterations(l.Element.Deps[0])
	return n != once && n != empty
}
