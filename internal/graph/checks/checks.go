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
	States   *frameworks.CheckRow // the matcher's row, if that says what the check accepts
	Unknown  []string             // fields on which the candidate rows differ
	Gaps     []Gap                // arguments without a meaning
	Kind     frameworks.Kind      // for a check, after negation
	Compares []frameworks.Comparison
	Negated  bool // the kind has no opposite, so the check rejects what it accepts
	Subject  Subject
	Operands []Operand
	Joined   Join
	Assumed  []resolve.Assumption
}

// Subject is what a check looks at.
type Subject struct {
	Source  frameworks.Source
	Node    syntax.Node   // not Valid for a source that is no node, or in a matcher
	Applied []syntax.Node // the arguments passed to a callable subject
	View    string
	Use     string
}

// Operand is a value that a check compares with or is limited by.
type Operand struct {
	Role    string
	Row     frameworks.Operand
	Node    syntax.Node // not Valid when Value states it
	Value   string      // what the name itself states, as the true in toBeTrue
	Matcher *Expression // when the operand is a matcher
	Item    bool        // it is one item of a list that the arguments make up
}

// Join says how a step combines with the check before it.
type Join string

const (
	JoinAnd Join = "and"
	JoinOr  Join = "or"
)

// Returned is what an expression evaluates to, and which step gives it.
type Returned struct {
	Is   string // the values of the field returns of a row
	Step int
}

// Gap is a link or operand without a meaning.
type Gap struct {
	At     syntax.Node
	Reason string
}

// Known says what the value of a node is an instance of where the caller knows
// more than the source at that place, as for a parameter of a helper.
type Known func(syntax.Node) (resolve.Identity, bool)

// Read gives the meaning of a whole chain or call. It evaluates nothing, and
// asks known, which may be nil, before the program. It is false if the
// outermost part has no meaning of its own: no row, or a use of what a check
// returned.
func Read(p *resolve.Program, set *frameworks.Set, known Known, call syntax.Node) (Expression, bool) {
	if known == nil {
		known = func(syntax.Node) (resolve.Identity, bool) { return resolve.Identity{}, false }
	}
	r := &reader{names: p, set: set, known: known, surface: call.Tree().Surface().Name}
	return r.read(call, r.set.Row)
}
