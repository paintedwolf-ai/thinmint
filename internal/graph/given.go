package graph

// notGiven lists the facts that lowering does not produce yet. Their zero value
// looks like a no. An entry goes when lowering fills the field.
var notGiven = map[string]bool{
	"Region.Settled": true,
}

// inPart lists those that lowering fills, but not wherever they hold: a message
// only where a row names it, not that of a guard, the effects of a call only as
// far as the function shows what it changes, and automatic members only where a
// table says whether a double has them.
var inPart = map[string]bool{
	"Check.Message":           true,
	"Operation.Effects":       true,
	"Value.DoubleAutoMembers": true,
}

// Given reports whether lowering fills a field of a fact wherever it holds, as in
// "Operation.Configuration". If it does not, a reader must take the zero value of
// the field as unknown.
func Given(field string) bool { return !notGiven[field] && !inPart[field] }

// GivenInPart reports whether lowering fills a field, though not wherever it holds.
func GivenInPart(field string) bool { return inPart[field] }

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
