package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
)

// A negated failure assertion rejects a matching throw. It catches others
// without requiring a throw, so this is not an expected-failure region.
func (r *reading) rejectFailure(s checks.Step, operands []*graph.Value, base *env, run func()) {
	c := r.newCheck(s.At, string(frameworks.Predicate), operands...)
	c.Variant, c.Fatal = "negated", failing(s.Row)
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	r.record(c)
	out := r.watch(s.At, func() { r.in("body", s.At, false, run) })
	types := r.failures(s)
	limited := c.Kind == "condition" || len(asked(s)) > 0 || s.Kind == frameworks.Snapshot
	passed := []flow{r.now}
	var failed []flow
	open := false
	for _, l := range out {
		if !l.thrown() {
			r.out = append(r.out, l)
			continue
		}
		match := min(r.accepts(types, l.failure), r.passes(s.Row.NeverAccepts, types, l.failure))
		if limited {
			match = min(match, perhaps)
		}
		f := r.catchWith(l, yes, caught{})
		switch match {
		case no:
			passed = append(passed, f)
		case yes:
			failed = append(failed, f)
		case perhaps:
			// The matcher intercepts even an implicit throw. Its verdict
			// is uncertain on both continuations.
			open = true
			passed = append(passed, f.uncertainContinuation())
			failed = append(failed, f.uncertainContinuation())
		}
	}
	if len(failed) > 0 {
		r.now = r.join(base, failed...)
		r.sometimesIf(len(passed) > 1 || passed[0].live(), func() { r.fail(s.At, s.Row, c) })
		passed = append(passed, r.now)
	}
	r.now = r.join(base, passed...)
	if open {
		r.mayNotTake(s.At, true)
	}
}
