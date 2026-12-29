// Package lifecycle finds the tests of a file, with what runs around them and
// what reaches them. docs/frontend.md describes the rows it reads.
package lifecycle

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Test is one registered test. It does not change after Discover returns it.
type Test struct {
	Name, Framework string
	Declaration     syntax.Node
	Body            syntax.Node   // the block that runs, not Valid when it is outside the tree
	Scopes          []Scope       // the classes and suites around it, outermost first
	Parent          *Test         // for a subtest, the same for all its siblings
	Excluded        excludedCalls // child registration sites and the helper paths on which they cannot run
	RowsUnknown     bool          // a table was found but its cases could not be listed
	Provisional     bool          // requires a registration reached while lowering the parent
	Via             []syntax.Node // the calls from the parent's body to the function that registers it, outermost first
	Runs            Verdict
	Lenient         *Verdict // where a failure is tolerated, if anywhere
	Before, After   []Hook   // as they run
	Inputs          []Input
	Rows            []Row
	Expects         []checks.Step // a failure expected of the whole body
	Prints          *Printed      // the output that the test must have
	Result          Result
	Gaps            []Gap
	Assumed         []resolve.Assumption // what finding the test and its hooks relies on without evidence
}

// FullName includes parent tests and excludes the index of a table row.
func (t *Test) FullName() string {
	if t.Parent == nil {
		return t.Name
	}
	return t.Parent.FullName() + "/" + t.Name
}

// Container lists the class and suite names enclosing a declaration.
func (t *Test) Container() (names []string) {
	for _, s := range t.Scopes {
		names = append(names, s.Name)
	}
	return names
}

// Printed is output that a declaration states for its test.
type Printed struct {
	Text     string
	AnyOrder bool // of its lines
}

// Scope is a class or suite around a test.
type Scope struct {
	Node syntax.Node
	Name string
}

// Condition holds when the expression has the value.
type Condition struct {
	At syntax.Node
	Is bool
}

// Build reports whether the build decides this condition. An unresolved
// build flag is never a runtime expression.
func (c Condition) Build() bool {
	arm := c.At.Parent()
	if !arm.Valid() || arm.Kind() != syntax.Arm || arm.One(syntax.PartTest) != c.At {
		return false
	}
	branch := arm.Parent()
	return branch.Valid() && branch.Attr(syntax.AttrDecided) == "build"
}

// Verdict says whether something applies. The zero value is not known. With
// conditions it applies only if all of them hold.
type Verdict struct {
	Runs, Never bool
	When        []Condition
}

// Hook is code that runs around a test.
type Hook struct {
	Result   Result
	Provider syntax.Node // callable that can also supply a parameter
	Body     syntax.Node
	Around   syntax.Node // where the test runs inside it. The hook is then in Before and After
	Shared   bool        // it runs once for the scope and not for each test
	Inputs   []Input
}

// Supplier identifies a named framework provider within one test. Providers
// with different names can use the same row and return the same type.
type Supplier struct {
	Framework, Name string
}

// Input is a value that reaches a test or hook from outside its body.
type Input struct {
	Target   syntax.Node // the parameter, field or name that holds it
	Name     string
	Through  string      // the values of the field through of a row
	Provider syntax.Node // a callable or a value, not Valid when it is outside the tree
	Provided string      // the provided value whose members have rows
	Supplier Supplier    // the framework provider requested by name
	Filled   syntax.Node // the annotation that passes the value, if one does
	Shared   bool
	Inputs   []Input // what the provider takes
}

// Row is one set of inputs.
type Row struct {
	At          syntax.Node
	Name        string
	Cells       []Cell
	Gaps        []Gap
	LiteralHash *[32]byte
	MaySkip     bool // an unread wrapper may mark just this row
}

// Cell gives one parameter or loop variable its value.
type Cell struct {
	Target, Value syntax.Node
	Key           *LoopKey
	Name          string      // resolved key of a named binding, empty for ordered inputs
	Doubt         []CellDoubt // calls that may have mutated this cell or a part of it before the row runs
	Opaque        bool        // stored table cell contains a runtime value that must not be re-evaluated at subtest start
}

// CellDoubt records a call or argument that may have changed a cell (or a
// nested part of it) without replacing the table spine itself.
type CellDoubt struct {
	At       syntax.Node // call or argument that received the value
	Part     syntax.Node // nested expression received; invalid means the whole cell
	Via      syntax.Node // unique loop node that every path to At passed through, if any
	Shared   bool        // true when the cell's value is also named by another row or reference
	Replaced bool        // true when the cell's row container was passed so this slot itself may be replaced
}

// LoopKey identifies a dense position or a written map key. A discarded
// map key still identifies the entry, but has no binding target.
type LoopKey struct {
	Loop, Target, Map syntax.Node
	Position          int
}

// Result says how the framework judges what the body returns.
type Result string

const (
	ResultIgnored Result = "ignored"
	ResultTruth   Result = "truth"
	ResultFailure Result = "failure"
	ResultSettles Result = "settles"
	ResultUnknown Result = "unknown" // it is judged, and how is not known
)

// Gap is something that is not known and could affect the test.
type Gap struct {
	At      syntax.Node
	Missing resolve.Identity
	Reason  string
	Rows    bool // only test-case row/parameter binding is unknown, not body control flow
	Values  bool // only values are open: nothing hides a check or ends the test
	Call    bool // At is a call of the test. Only who cannot follow it does not know what it does
}

// Unclassified is a declaration that may be a test, because a name on it
// resolves neither to a row nor into the tree.
type Unclassified struct {
	Declaration, At syntax.Node
	Parent          *Test
	Via             []syntax.Node // as for a registered test
	Missing         resolve.Identity
	Named           bool // it has the name that a runner looks for
}

// Settled reports whether the declaration is taken for no test all the same. The
// name on it is known to come from outside, and nothing else speaks for a test.
func (u Unclassified) Settled() bool { return u.Missing.Outcome != resolve.Unknown && !u.Named }
