// Package resolve answers which declaration a name refers to, across the files
// of one scan. docs/frontend.md describes how.
package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// Names is what the resolver asks the framework tables.
type Names interface {
	Supplies(surface, module, member string) (found, macro bool)
	Ambient(surface, name string) bool
}

// Program links the trees of one scan. It is safe for concurrent use, and
// remembers its answers.
type Program struct {
	trees   map[string]*syntax.Tree
	support map[string][]byte
	names   Names
}

// Touch is what a part of the source does to bindings outside it.
type Touch struct {
	Reads, Writes, Captures []Binding
	Complete                bool // false if source that is not modeled may touch others
}

// Constant is a literal, or a list or record of constants.
type Constant struct {
	At          syntax.Node
	Literal     syntax.LiteralValue
	Keys, Items []Constant
	// Shared lists the calls that received this list or record through a
	// variable. Any of them could have changed it.
	Shared []syntax.Node
}

// Base is a base class that is not in the tree.
type Base struct {
	At syntax.Node // the type or call that names it
	Identity
}

const unwritten = "the resolver is not written"

// New links trees. support holds files that are not source, by path, such as
// go.mod and Cargo.toml.
func New(trees []*syntax.Tree, support map[string][]byte, names Names) *Program {
	p := &Program{trees: map[string]*syntax.Tree{}, support: support, names: names}
	for _, t := range trees {
		p.trees[t.Path()] = t
	}
	return p
}

// Tree returns the tree of a file.
func (p *Program) Tree(path string) (*syntax.Tree, bool) {
	t, ok := p.trees[path]
	return t, ok
}

// Identity resolves a name, a member, a type, a call by its callee, or an
// annotation by its value. A name that a declaration, pattern or import gives
// resolves too.
func (p *Program) Identity(syntax.Node) Identity { return Identity{Reason: unwritten} }

// Member resolves a member node whose object is known to hold an instance of a
// type, or to be a module, class or object, that Type or Identity gave. It is
// how a caller that knows what a receiver holds asks about t.Errorf.
// Identity(member) is Member of what the source says of the object.
func (p *Program) Member(of Identity, member syntax.Node) Identity {
	return Identity{Reason: unwritten}
}

// Named is Member for a name that no node states, such as a constructor.
func (p *Program) Named(of Identity, name string) Identity { return Identity{Reason: unwritten} }

// Path resolves a dotted path, such as the text in patch("shop.price"), as an
// import at a node would.
func (p *Program) Path(at syntax.Node, dotted string) Identity { return Identity{Reason: unwritten} }

// Type is the established type of an expression.
func (p *Program) Type(syntax.Node) Identity { return Identity{Reason: unwritten} }

// Kinds lists what the value of an expression can be, in the words of the rule
// value.types. It is empty if the type is not established or is not built in.
func (p *Program) Kinds(syntax.Node) []string { return nil }

// Lineage lists a class and the bases it inherits from, in the order members
// are looked up. outside holds the bases that are not in the tree, or that do
// not resolve.
func (p *Program) Lineage(class syntax.Node) (classes []syntax.Node, outside []Base) {
	return []syntax.Node{class}, nil
}

// Declares lists the members of a class itself, including those that another
// declaration adds to it.
func (p *Program) Declares(class syntax.Node) []syntax.Node { return nil }

// Macro gives the macro that a function is really a use of. TEST(a, b) { } reads
// as a function without a result until the preprocessor runs. The outcome is
// Unknown if it could be either. It is false for an ordinary function.
func (p *Program) Macro(function syntax.Node) (Identity, bool) { return Identity{}, false }

// Functions lists the functions that an expression may be. complete is false if
// there may be others.
func (p *Program) Functions(syntax.Node) (fns []syntax.Node, complete bool) { return nil, false }

// Constant evaluates an expression that is fixed in the source.
func (p *Program) Constant(syntax.Node) (Constant, bool) { return Constant{}, false }

// Touches lists the bindings read, written and captured inside a node.
func (p *Program) Touches(syntax.Node) Touch { return Touch{} }

// Uses lists the nodes that read or write a binding.
func (p *Program) Uses(Binding) []syntax.Node { panic(unwritten) }

// Dependencies lists the files that the meaning of a file depends on.
func (p *Program) Dependencies(path string) []string { panic(unwritten) }
