package graph

// notGiven lists the facts that lowering does not produce yet. Their zero value
// looks like a no. An entry goes when lowering fills the field. Two are filled in
// part: a message only where a row names it, not that of a guard, and automatic
// members only where a table says whether a double has them.
var notGiven = map[string]bool{
	"Check.Message":           true,
	"Operation.Effects":       true,
	"Region.Settled":          true,
	"Summary.Outputs":         true,
	"Value.DoubleAutoMembers": true,
}

// Given reports whether lowering fills a field of a fact, as in
// "Operation.Effects". If it does not, a reader must take the zero value of the
// field as unknown.
func Given(field string) bool { return !notGiven[field] }

// The words that Value.Type can hold. Without one, the type is not known.
const (
	TextType       = "text"
	NumberType     = "number"
	BoolType       = "bool"
	NullType       = "null"
	BytesType      = "bytes"
	PatternType    = "pattern"
	SymbolType     = "symbol"
	CollectionType = "collection"
	ArrayType      = "array" // a sequence whose length is not fixed
)

// ValueTypes lists the words that Value.Type can hold.
func ValueTypes() []string {
	return []string{TextType, NumberType, BoolType, NullType, BytesType, PatternType, SymbolType, CollectionType, ArrayType}
}
