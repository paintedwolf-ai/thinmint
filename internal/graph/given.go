package graph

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
