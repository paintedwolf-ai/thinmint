package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// An eager async call runs immediately. A throw which escapes it rejects
// the result instead of transferring control to the caller's handler.
func (c call) eager(fn *closure, s *summary) *graph.Value {
	if s.suspends {
		v := c.unresolved("effects across an asynchronous suspension")
		c.leaves(v, fn.node, s, true)
		return v
	}
	base := c.fork()
	var result *graph.Value
	out := c.exits(func() {
		if inTest, _ := c.TestCode(fn.node); inTest {
			result = c.enter(fn)
		} else {
			result = c.through(fn, s, c.operationSite())
		}
	})
	returned := c.now.live()
	var rejected *failure
	c.take(base, out, func(l *leaving) bool {
		if !l.thrown() {
			return false
		}
		if rejected == nil {
			rejected = &failure{}
			*rejected = l.failure
			rejected.value = l.value
		} else {
			*rejected = failure{unknown: true}
		}
		l.flow = c.catchWith(*l, yes, caught{pending: true})
		return true
	})
	v := c.derived(c.at, "pending", result)
	v.AlwaysTruthy = true
	c.about[v] = about{later: func(at syntax.Node) *graph.Value {
		if rejected == nil {
			return result
		}
		l := leaving{by: byThrow, failure: *rejected, value: rejected.value}
		if !returned {
			c.leave(l, at)
			return nil
		}
		c.unknown(unknown{reason: "a result that may reject", at: at, extent: graph.CallExtent, reach: []*graph.Value{v}, mayExit: true})
		c.mayLeave(l, at, nil)
		return result
	}}
	return v
}
