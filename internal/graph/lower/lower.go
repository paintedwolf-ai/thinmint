// Package lower turns a test into facts. No other package builds facts from
// source.
package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Lowerer lowers the tests of one scan. It is safe for concurrent use.
type Lowerer struct {
	program *resolve.Program
	set     *frameworks.Set
}

// New returns the lowerer for a program.
func New(p *resolve.Program, set *frameworks.Set) *Lowerer { return &Lowerer{p, set} }

// Test lowers one test.
func (l *Lowerer) Test(t *lifecycle.Test) *graph.Test {
	panic("tests are not lowered yet")
}
