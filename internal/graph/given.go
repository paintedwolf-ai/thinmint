package graph

// The words that Value.Type can hold. Without one, the type is not known.
const (
	TextType       = "text"
	NumberType     = "number"
	BoolType       = "bool"
	NullType       = "null"
	BytesType      = "bytes"
	CollectionType = "collection"
	ArrayType      = "array" // a sequence whose length is not fixed
)
