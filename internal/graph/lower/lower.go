// Package lower turns a test into facts. No other package builds facts from
// source.
package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Test lowers one test.
func Test(p *resolve.Program, set *frameworks.Set, t *lifecycle.Test) *graph.Test {
	panic("tests are not lowered yet")
}
