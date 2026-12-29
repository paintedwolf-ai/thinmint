// Package resolve answers which declaration a name refers to, across the files
// of one scan. docs/frontend.md describes how.
package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// Names is what the resolver asks the framework tables.
type Names interface {
	Supplies(surface, module, member string) (found, macro bool)
	Ambient(surface, name string) bool
	// Result is the full name of the type that a call of something outside the
	// tree gives.
	Result(surface string, callee Identity) (name string, ok bool)
}

// Touch is what a part of the source does to bindings outside it.
type Touch struct {
	Reads, Writes, Captures []Binding
	Complete                bool // false if source that is not modeled may touch others
	Assumed                 []Assumption
}

// Constant is a literal, or a list or record of constants.
type Constant struct {
	At          syntax.Node
	Literal     syntax.LiteralValue
	Keys, Items []Constant
	// Shared lists arguments and receiver calls that got this value through a
	// variable. Any of them could have changed it and what is in it. A call that
	// received only one of the items is listed there. The call around the place
	// that was asked about is left out, unless it can have run before.
	Shared []syntax.Node
	// SharedVia maps a Shared use to the unique loop node that every path from
	// this value to that use passed through as the loop's item.
	SharedVia map[syntax.Node]syntax.Node
	// Assumed is set on the whole value, and not on what is in it.
	Assumed []Assumption

	opaque bool // Entries knows the slot but cannot describe its contents
	typed  bool // a declaration on the way to the value states a type
	sized  bool // and the value was in a variable, which may be of a small type
}

// Base is a base class that is not in the tree.
type Base struct {
	At syntax.Node // the type or call that names it
	Identity
}
