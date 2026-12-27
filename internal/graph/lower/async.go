package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// An eager call creates the built-in handle independently of its contents.
func (r *reading) handleType(s checks.Step, handle *graph.Value, operands []*graph.Value) bool {
	if handle == nil || handle.Kind != "pending" || handle.Unknown || handle.Mutated || handle.Killed || r.replaced {
		return false
	}
	if o := r.about[handle].later; o == nil || !o.eager {
		return false
	}
	if s.Row.TypeMatch != "subtype" || len(operands) != 1 || len(s.Operands) != 1 || s.Operands[0].Role != frameworks.AsExpected || s.Operands[0].Matcher != nil {
		return false
	}
	token, n := operands[0], s.Operands[0].Node
	if token == nil || token.Kind != "type" || token.Unknown || token.Mutated || token.Killed || !n.Valid() || n.Kind() != syntax.Name || token.Span != spanOf(n) {
		return false
	}
	id := r.Identity(n)
	return id.Outcome == resolve.External && len(id.Assumed) == 0 && slices.Contains(r.rules.ImportImplicit.Modules, id.Module) && slices.Equal(r.rules.ValueTypes[id.FullName()], []string{"pending"})
}

// An observation reads a pending value at an await or a runner boundary.
type observation struct {
	read      func(syntax.Node) *graph.Value
	eager     bool // the call has already run
	mayReject bool // it has both a normal and a rejecting outcome
}

func deferredResult(read func(syntax.Node) *graph.Value) about {
	return about{later: &observation{read: read}}
}

// Keep creation and observation on their respective paths. A branch
// which never called the helper has no result to observe.
type rejection struct{ pending *graph.Unknown }
type observed rejection

// An unresolved runner result can add a failure to this path alone.
type unsettled struct{}

// An eager async call runs immediately. A throw which escapes it rejects
// the result instead of transferring control to the caller's handler.
func (c call) eager(fn *closure, s *summary) *graph.Value {
	run := func() *graph.Value {
		if s.suspends {
			fn.called = true
			unresolved := c.unresolved("effects across an asynchronous suspension")
			c.leaves(unresolved, fn.node, s, true)
			return unresolved
		}
		if inTest, _ := c.TestCode(fn.node); inTest {
			return c.enter(fn)
		}
		return c.through(fn, s, c.operationSite())
	}
	// An immediate await observes exits in the current handler, including
	// implicit assertion failures with their original check identity.
	if parent := c.at.Parent(); parent.Valid() && parent.Kind() == syntax.Await {
		return run()
	}
	base := c.fork()
	before := len(c.test.Checks)
	var result *graph.Value
	// Conditional throws are observable even when the caller has no
	// handler yet. Do not fold them into a test assertion.
	out := c.watch(c.at, func() { result = run() })
	returned := c.now.live()
	var rejected *failure
	var mixed bool
	c.take(base, out, func(l *leaving) bool {
		if l.by != byThrow || l.settled {
			return false
		}
		mixed = mixed || l.exit.Check == nil
		if rejected == nil {
			cause := l.failure
			rejected = &cause
			rejected.value = l.value
		} else {
			*rejected = failure{unknown: true}
		}
		l.flow = c.catchWith(*l, yes, caught{contained: true})
		return true
	})
	v := c.derived(c.at, "pending", result)
	v.Truth = truthWhen(convertsTruth(c.rules.ValueFalsy), graph.HandleTruth)
	if inner := c.about[result].later; rejected == nil && inner != nil && inner.eager {
		c.about[v] = about{later: inner}
		return v
	}
	// The call ran. An unobserved failure need not fail the test.
	var pending *graph.Unknown
	if c.live() && (rejected != nil || len(c.test.Checks) != before) {
		pending = &graph.Unknown{
			Reason: "an asynchronous failure whose result may go unobserved", Site: spanOf(c.at),
			Extent: graph.CallExtent, Reach: []*graph.Value{v}, MayExit: true,
		}
		c.rejections = append(c.rejections, pending)
		c.record(rejection{pending})
	}
	read := func(at syntax.Node) *graph.Value {
		if pending != nil && c.live() {
			c.record(observed{pending})
		}
		if rejected == nil {
			return result
		}
		l := leaving{by: byThrow, failure: *rejected, value: rejected.value}
		if !returned {
			c.leave(l, at)
			return nil
		}
		if mixed || c.watched > 0 {
			c.unknown(unknown{reason: "a result that may reject", at: at, extent: graph.CallExtent, reach: []*graph.Value{v}, mayExit: true})
		}
		c.mayLeave(l, at, nil)
		return result
	}
	c.about[v] = about{later: &observation{read: read, eager: true, mayReject: returned && mixed}}
	return v
}
