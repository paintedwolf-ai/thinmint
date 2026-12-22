// Package resolve answers which declaration a name refers to, across the files
// of one scan. docs/frontend.md describes how.
package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// Names is what the resolver asks the framework tables.
type Names interface {
	Supplies(surface, module, member string) bool
	Ambient(surface, name string) bool
}

// Program links the trees of one scan. It is safe for concurrent use.
type Program struct {
	trees   []*syntax.Tree
	support map[string][]byte
	names   Names
}

// New links trees. support holds files that are not source, by path, such as
// go.mod and Cargo.toml.
func New(trees []*syntax.Tree, support map[string][]byte, names Names) *Program {
	return &Program{trees: trees, support: support, names: names}
}

// Outcome says how far an identity is known.
type Outcome uint8

const (
	Unknown Outcome = iota
	Definite
	External
)

// Identity is what a name, member, type or callee refers to.
type Identity struct {
	Outcome    Outcome
	Decl       syntax.Node   // Definite
	Module     string        // External
	Members    []string      // External
	Binding    Binding       // the binding that was read
	Reason     string        // Unknown
	Candidates []syntax.Node // Unknown
	Assumed    []Assumption
}

// Binding is a name in a scope or a module. It is comparable.
type Binding struct {
	Scope        syntax.Node
	Module, Name string
}

// Assumption is what an identity relies on without evidence in the source.
type Assumption struct {
	Reason, Name string
	At           syntax.Node
}

// Touch is what a part of the source does to bindings outside it.
type Touch struct {
	Reads, Writes, Captures []Binding
	Complete                bool
}

// Constant is a literal, or a list or record of constants.
type Constant struct {
	At          syntax.Node
	Literal     syntax.LiteralValue
	Keys, Items []Constant
}

const unwritten = "the resolver is not written"

// Identity resolves a name, member, type or callee.
func (p *Program) Identity(syntax.Node) Identity { return Identity{Reason: unwritten} }

// Path resolves a dotted path, such as the text in patch("shop.price"), as the
// code at a node would.
func (p *Program) Path(at syntax.Node, dotted string) Identity { return Identity{Reason: unwritten} }

// Type is the established type of an expression.
func (p *Program) Type(syntax.Node) Identity { return Identity{Reason: unwritten} }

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
