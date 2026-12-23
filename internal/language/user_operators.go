package language

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// UserOperators has the operators that a type can define, and for each the methods
// that may run for it. Without a method the name is not known.
type UserOperators map[string][]string

// Overloadable lists the operators of the tree, and words for what no operator
// writes.
var Overloadable = []string{
	"eq", "ne", "same", "not_same", "loose_eq", "loose_ne", "lt", "le", "gt", "ge",
	"compare", "in", "not_in", "has_key", "matches", "not_matches", "and", "or", "coalesce", "not",
	"add", "sub", "mul", "div", "floor_div", "mod", "pow", "pos", "matmul", "ushr",
	"neg", "bit_and", "bit_or", "bit_xor", "bit_not", "bit_clear", "shl", "shr", "concat", "address",
	"dereference", "send", "receive", "propagate", "attempt", "pipe", "truth", "text", "size", "iterate", "index",
}

// Has says whether a type can define an operator.
func (o UserOperators) Has(op string) bool {
	_, ok := o[op]
	return ok
}

func (o *UserOperators) DecodeDoc(n *docload.Node) error {
	if !n.IsObject() {
		return n.Errorf("expected an object")
	}
	*o = UserOperators{}
	for _, op := range n.Keys() {
		methods := n.Object[op]
		if !slices.Contains(Overloadable, op) {
			return methods.Errorf("%q is not an operator", op)
		}
		(*o)[op] = []string{}
		for _, m := range methods.List {
			name, ok := m.Text()
			if !ok {
				return m.Errorf("expected the name of a method")
			}
			(*o)[op] = append((*o)[op], name)
		}
		if !methods.IsList() {
			return methods.Errorf("expected a list of methods")
		}
	}
	return nil
}
