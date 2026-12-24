package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/defect"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// guarded runs one step of the analysis of these tests and says whether it came
// to its end. If a defect stops it, that is a scanner error of the tests, and no
// answer about them counts as complete. The scan goes on.
func (r *Report) guarded(step string, run func(), tests ...*graph.Test) (done bool) {
	defer func() {
		at := recover()
		if at == nil {
			return
		}
		if r.failed == nil {
			r.failed = map[*graph.Test]bool{}
		}
		for _, t := range tests {
			r.failed[t] = true
		}
		t := tests[0]
		r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: t.Path, Reason: fmt.Sprintf("%s (line %d): %s failed: %s", t.Name, t.Line, step, defect.Describe(at))})
	}()
	run()
	return true
}
