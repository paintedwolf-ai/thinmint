// Package lifecycle finds the tests of a file, with what runs around them and
// what reaches them.
package lifecycle

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Test is one registered test.
type Test struct {
	Name, Framework string
	Declaration     syntax.Node
	Body            syntax.Node // not Valid when it is outside the tree
	Parent          *Test       // for a subtest
	Runs            Verdict
	Before, After   []Hook // as they run
	Inputs          []Input
	Rows            []Row
	Expects         []checks.Step // a failure expected of the whole body
	Result          Result
	Gaps            []Gap
}

// Verdict says whether a test runs. The zero value is not known.
type Verdict struct {
	Runs, Never bool
	If          syntax.Node // the condition, if it depends on one
}

// Hook is code that runs around a test.
type Hook struct {
	Body    syntax.Node
	Scope   string // file, class, suite or function
	Shared  bool   // it runs once for the scope and not for each test
	Ordered bool   // its place among the hooks of its scope is documented
}

// Input is a value that reaches a test from outside its body.
type Input struct {
	Target   syntax.Node // the parameter, field or name that holds it
	Through  string      // the values of the field through of a row
	Provider syntax.Node // not Valid when it is outside the tree
	Provided string      // the provided value whose members have rows
	Shared   bool
}

// Row is one set of inputs, in the order of the parameters.
type Row struct {
	At     syntax.Node
	Name   string
	Values []syntax.Node
}

// Result says how the framework judges what the body returns.
type Result string

const (
	ResultIgnored Result = "ignored"
	ResultTruth   Result = "truth"
	ResultFailure Result = "failure"
	ResultSettles Result = "settles"
)

// Gap is something outside the tree that could affect the test.
type Gap struct {
	At      syntax.Node
	Missing resolve.Identity
}

// Discover returns the tests of a file.
func Discover(p *resolve.Program, set *frameworks.Set, t *syntax.Tree) []*Test {
	panic("tests are not discovered yet")
}
