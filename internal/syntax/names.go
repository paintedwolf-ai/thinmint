package syntax

// Kind is a kind of node. The set is closed.
type Kind string

const (
	Module       Kind = "module"
	Import       Kind = "import"
	Function     Kind = "function"
	Class        Kind = "class"
	Field        Kind = "field"
	Parameter    Kind = "parameter"
	Annotation   Kind = "annotation"
	Block        Kind = "block"
	Binding      Kind = "binding"
	Branch       Kind = "branch"
	Arm          Kind = "arm"
	Resource     Kind = "resource"
	Call         Kind = "call"
	Argument     Kind = "argument"
	Lambda       Kind = "lambda"
	Member       Kind = "member"
	Index        Kind = "index"
	Name         Kind = "name"
	Literal      Kind = "literal"
	Template     Kind = "template"
	Collection   Kind = "collection"
	Entry        Kind = "entry"
	OperatorNode Kind = "operator"
	Conversion   Kind = "conversion"
	Range        Kind = "range"
	Await        Kind = "await"
	Pattern      Kind = "pattern"
	Type         Kind = "type"
	Opaque       Kind = "opaque"
	Loss         Kind = "loss"
)

// Part names children of a node. The set is closed.
type Part string

const (
	PartItems       Part = "items"
	PartPath        Part = "path"
	PartNames       Part = "names"
	PartAnnotations Part = "annotations"
	PartParameters  Part = "parameters"
	PartBody        Part = "body"
	PartBases       Part = "bases"
	PartMembers     Part = "members"
	PartType        Part = "type"
	PartValue       Part = "value"
	PartTarget      Part = "target"
	PartValues      Part = "values"
	PartTargets     Part = "targets"
	PartArms        Part = "arms"
	PartPatterns    Part = "patterns"
	PartTest        Part = "test"
	PartPattern     Part = "pattern"
	PartCallee      Part = "callee"
	PartArguments   Part = "arguments"
	PartObject      Part = "object"
	PartName        Part = "name"
	PartKeys        Part = "keys"
	PartParts       Part = "parts"
	PartTag         Part = "tag"
	PartEntries     Part = "entries"
	PartKey         Part = "key"
	PartOperands    Part = "operands"
	PartFrom        Part = "from"
	PartTo          Part = "to"
	PartInside      Part = "inside"
	PartUnread      Part = "unread"
)

// Attr names an attribute that holds one of several values, or a text.
type Attr string

const (
	AttrName     Attr = "name"
	AttrText     Attr = "text"
	AttrLabel    Attr = "label"
	AttrForm     Attr = "form"
	AttrOp       Attr = "op"
	AttrOps      Attr = "ops"
	AttrBy       Attr = "by"
	AttrTarget   Attr = "target"
	AttrDecided  Attr = "decided"
	AttrBinds    Attr = "binds"
	AttrValue    Attr = "value"
	AttrSpace    Attr = "space"
	AttrNumber   Attr = "number"
	AttrType     Attr = "type"
	AttrVariadic Attr = "variadic"
	AttrSpread   Attr = "spread"
	AttrReason   Attr = "reason"
)

// Flag names an attribute that is true or false. Modifiers are flags.
type Flag string

const (
	IsConst    Flag = "const"
	IsDeclares Flag = "declares"
	IsComputed Flag = "computed"
	IsErased   Flag = "erased"
	IsReexport Flag = "reexport"
	IsRemoves  Flag = "removes"
	IsComplete Flag = "complete"
	IsJumps    Flag = "jumps"
)

// Operator is the one spelling of an operator in every language.
type Operator string

const (
	OpCompare     Operator = "compare"
	OpEq          Operator = "eq"
	OpAnd         Operator = "and"
	OpOr          Operator = "or"
	OpNot         Operator = "not"
	OpAdd         Operator = "add"
	OpSub         Operator = "sub"
	OpMul         Operator = "mul"
	OpPos         Operator = "pos"
	OpNeg         Operator = "neg"
	OpBitAnd      Operator = "bit_and"
	OpVoid        Operator = "void"
	OpTypeTag     Operator = "type_tag"
	OpBitNot      Operator = "bit_not"
	OpAddress     Operator = "address"
	OpDereference Operator = "dereference"
)

// Operators lists every operator.
var Operators = []Operator{
	OpCompare, OpEq, OpAnd, OpOr, OpNot, OpAdd, OpSub, OpMul, OpPos, OpNeg, OpBitAnd, OpVoid, OpTypeTag, OpBitNot, OpAddress, OpDereference,
}
