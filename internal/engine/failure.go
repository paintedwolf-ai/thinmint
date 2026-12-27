package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/defect"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A file comparison can fail outside any one test, including while pairing
// revisions. Only errors from the partial report can still be trusted.
func (r *Report) guardedFile(path string, run func()) (done bool) {
	defer func() {
		if at := recover(); at != nil {
			r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: path, Reason: "comparing the tests of the file failed: " + defect.Describe(at)})
		}
	}()
	run()
	return true
}

// guarded attributes a failed step to its test and marks its answers incomplete.
func (r *Report) guarded(step string, run func(), t *graph.Test) {
	defer func() {
		at := recover()
		if at == nil {
			return
		}
		if r.failed == nil {
			r.failed = map[*graph.Test]bool{}
		}
		r.failed[t] = true
		r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: t.Path, Reason: fmt.Sprintf("%s (line %d): %s failed: %s", t.Name, t.Line, step, defect.Describe(at))})
	}()
	run()
}
