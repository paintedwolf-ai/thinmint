// Package checks reads a call or a chain as the checks it makes.
package checks

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Expression is the meaning of a whole chain or call.
type Expression struct {
	Steps []Step // in the order they are evaluated
	Value Returned
	Gaps  []Gap // the first link without a row, after which nothing is known
}

// Step is one link of a chain, or the call itself. The meaning of a check with a
// gap is unknown.
type Step struct {
	At       syntax.Node
	Row      *frameworks.CheckRow // never nil
	States   *frameworks.CheckRow // the matcher row that determines what is accepted
	Unknown  []string             // fields on which the candidate rows differ
	Gaps     []Gap                // arguments without a meaning
	Kind     frameworks.Kind      // for a check, after negation
	Compares []frameworks.Comparison
	Negated  bool // the kind has no opposite, so the check rejects what it accepts
	Subject  Subject
	Operands []Operand
	Replaces Replaced // for a double
	Each     bool     // every element of the subject must pass
	Gives    Chain    // of what a resource binds or a decorator passes on
	Sets     []Step   // for an expected call: the links that say what it gives, in order
	Joined   Join
	Assumed  []resolve.Assumption

	others string // what the double says of other calls, before what its row says
}

// ValueOperands returns the operands that carry values for the step.
// Handles and failure messages do not.
func (s Step) ValueOperands() []Operand {
	var out []Operand
	for _, o := range s.Operands {
		if o.CarriesValue() {
			out = append(out, o)
		}
	}
	return out
}

// Subject is what a check looks at.
type Subject struct {
	Source  frameworks.Source
	Node    syntax.Node   // not Valid for a source that is no node, or in a matcher
	Applied []syntax.Node // the arguments passed to a callable subject
	Others  []syntax.Node // the functions after the first, if the check runs several
	Called  bool          // it is a function, and the check is about what it returns
	View    string
	Use     string
}

// Replaced is the binding that a double replaces: the one that a path names, or
// a member of an object.
type Replaced struct{ Path, Object, Member syntax.Node }

// Operand is a value that a check compares with or is limited by.
type Operand struct {
	Role      frameworks.Role
	Row       frameworks.Operand
	Node      syntax.Node         // not Valid when Value states it
	Label     string              // of the argument, for one that the row does not name
	Value     frameworks.Constant // what the name itself states, as the true in toBeTrue
	Matcher   *Expression         // when the operand is a matcher
	Arguments []Operand           // of a call that is described and not made
	Item      bool                // it is one item of a list that the arguments make up

	linked bool // a link of the chain states it, and not the row of the check
}

// CarriesValue reports whether the operand carries a value for its step.
// Handles and failure messages do not.
func (o Operand) CarriesValue() bool {
	return o.Role != frameworks.AsMessage && o.Role != frameworks.AsHandle
}

// Join says how a step combines with the check before it.
type Join string

const (
	JoinAnd Join = "and"
	JoinOr  Join = "or"
)

// Returned is what an expression evaluates to, and which step gives it.
type Returned struct {
	Is    string // the values of the field returns of a row
	Step  int    // or -1 if it is a member of what the caller holds
	Chain Chain  // what a later link on the value continues
	Sets  string // for a member that is only read: what a double is told by writing it
}

// Chain is how far a chain has been read. A caller keeps it with the value and
// gives it back unchanged. The zero value is no chain.
type Chain struct {
	Settles string // what the subject has been settled to, if anything
	Path    string // the members from the value that the chain began with, if they have no meaning of their own

	compile     bool   // the type checker evaluates every link
	name, words string // the words are apart by spaces
	members     bool   // a member without a row is another value of the chain
	next, rest  bool   // the next check is negated, or every later check is
	view        string // what the checks look at of the subject, until a link joins another
	each        bool   // the checks look at every element of the subject
	notEach     bool   // and one element must fail
	joined      Join
	given       *Chain   // what the value gives, if that is another chain
	others      string   // what the double says of a call that no expected call accepts
	doubts      []string // fields that an earlier link left open and that change every later check
	gaps        []Gap    // what an earlier link holds and has no meaning
}

// Held is what a caller knows of a value.
type Held struct {
	Identity resolve.Identity // what it is an instance of
	From     syntax.Node      // the expression that gave the value, if one did
	PerTest  bool             // a fixture makes it anew for each test
	Chain    Chain
}

// Gap is a link or operand without a meaning.
type Gap struct {
	At     syntax.Node
	Reason string
}

// Known says what a node holds where the caller knows more than the source at
// that place, as for a parameter of a helper or a variable with a chain.
type Known func(syntax.Node) (Held, bool)

// Context is what a reading depends on beside the source.
type Context struct {
	Program Names // a resolve.Program
	Set     *frameworks.Set
	Runners []string // the frameworks that may run the code, or none if that is not known
	Known   Known    // asked before the program. It may be nil.
}

// Read gives the meaning of a whole chain or call. It evaluates nothing, and
// is false if the outermost part has no meaning of its own: no row, or a use of
// what a check returned.
func Read(in Context, call syntax.Node) (Expression, bool) {
	r := in.reader(call)
	return r.read(call, r.set.Row)
}

// Matcher reads a value that the equality of the language asks, such as a
// tolerance that == compares by. It is false for every other value.
func Matcher(in Context, value syntax.Node) (Expression, bool) {
	r := in.reader(value)
	return r.read(value, r.equal)
}

// Facts is what a table needs to know of one call to choose its row. relied gives
// what the answers that were asked for assume.
func Facts(in Context, one syntax.Node) (facts frameworks.Call, relied func() []resolve.Assumption) {
	c := in.call(one)
	return c.facts(), func() []resolve.Assumption { return c.relied }
}

// At finds what a source names in one call, by the names that the row gives its
// parameters. If open is set, something there cannot be placed.
func At(in Context, one syntax.Node, takes *frameworks.Takes, s frameworks.Source) (nodes []syntax.Node, open bool) {
	c := in.call(one)
	if takes != nil {
		c.parameters = takes.Names
	}
	f := c.at(s)
	return f.nodes, f.open
}

func (in Context) call(one syntax.Node) *call {
	l := link{node: one}
	if all := links(one); len(all) > 0 {
		l = all[len(all)-1]
	}
	return newCall(in.reader(one), l)
}

func (in Context) reader(n syntax.Node) *reader {
	known := in.Known
	if known == nil {
		known = func(syntax.Node) (Held, bool) { return Held{}, false }
	}
	return &reader{names: in.Program, set: in.Set, runners: in.Runners, known: known, surface: n.Tree().Surface().Name}
}
