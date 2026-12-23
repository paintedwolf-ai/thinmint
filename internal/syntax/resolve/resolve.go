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
	// Shared lists the calls that received this list or record through a
	// variable. Any of them could have changed it and what is in it. A call that
	// received only one of the items is listed there. The call around the place
	// that was asked about is left out, unless it can have run before.
	Shared []syntax.Node
	// Assumed is set on the whole value, and not on what is in it.
	Assumed []Assumption

	typed bool // a declaration on the way to the value states a type
	sized bool // and the value was in a variable, which may be of a small type
}

// Base is a base class that is not in the tree.
type Base struct {
	At syntax.Node // the type or call that names it
	Identity
}

// Macro gives the macro that a function is really a use of. TEST(a, b) { } reads
// as a function without a result until the preprocessor runs. The outcome is
// Unknown if it could be either. It is false for an ordinary function.
func (p *Program) Macro(function syntax.Node) (Identity, bool) { return Identity{}, false }

// Spelling gives the text that a macro makes of a name, after the macros of the
// tree have replaced it. In TEST(Shop, MAYBE_Sells), with one plain
// #define MAYBE_Sells DISABLED_Sells before it, that is DISABLED_Sells. It is false
// if the name has several definitions, one that is only made in an arm of an #if,
// or one that is not a single name.
func (p *Program) Spelling(name syntax.Node) (string, bool) { return "", false }
