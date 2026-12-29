package graph

// BindingMatch compares the names written as check operands.
type BindingMatch uint8

const (
	BindingUnknown BindingMatch = iota
	SameBinding
	NotSameBinding
)

// TypeDomain describes the accepted values before negation. A check can
// assert a type without establishing which concrete values satisfy it.
type TypeDomain uint8

const (
	UnknownDomain TypeDomain = iota
	TextDomain
	BooleanDomain
	NumberDomain
	IntegerOrBoolDomain
	FloatDomain
	ListDomain
	ObjectDomain
	PendingDomain
)

// CheckRelation preserves the original relation stated by a check's row,
// including negation, whether an enclosing check reversed it, view, and
// comparison flags, even when lowering cannot evaluate the check and sets
// Check.Kind to "condition".
//
// Present distinguishes an explicit step relation (including an empty Kind,
// such as expected-failure rows) from a synthetic check with no step relation.
// Evaluators must not read CheckRelation to replay or prove constraints.
type CheckRelation struct {
	Present  bool
	Kind     string
	Negated  bool
	Opposite bool // enclosing check/assertion reversed the step's meaning
	View     string
	Compares []string
	Open     bool // step had unread arguments (Gaps) or unresolved row fields (Unknown)
}

type Check struct {
	Comparison *Value // condition split into operands during lowering
	CallSite   Span
	SameType   bool // equality requires the same operand type
	Fatal      bool
	Binding    BindingMatch
	Accepts    TypeDomain
	Relation   CheckRelation
	Caught     *Value
	Span
	Kind, Expr, Variant string
	ExpressionHash      [32]byte // parsed subject, independent of displayed text
	ExpectedFailures    []string
	Operands, Controls  []*Value
	Message             *Value
	Original            []string
}
