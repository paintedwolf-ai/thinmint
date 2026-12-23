package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// subtest runs a test that this one starts and waits for. Its checks are those
// of the outer test, which it can fail but not stop.
func (c call) subtest() bool {
	row, body, ok := c.registration()
	if !ok || row.Registers != "test" {
		return false
	}
	fn := c.about[body].runs
	if fn == nil {
		return false
	}
	handle := c.made(c.at, "id")
	handle.AlwaysTruthy = true
	handle.TestingHandle = c.Handle(c.test.Lang, row.Provides)
	c.about[handle] = about{instance: &resolve.Identity{Outcome: resolve.External, Module: row.Provides}}
	c.operation().Origin.Total = true
	c.inner[fn.node.One(syntax.PartBody)] = true
	base := c.fork()
	out := c.exits(func() { call{walker: c.walker, at: c.at, arguments: []argument{{value: handle}}}.enter(fn) })
	ended := []flow{c.now}
	var failed []leaving
	for _, l := range out {
		switch {
		case l.to != nil || l.by != bySkip && l.by != byFailure:
			c.out = append(c.out, l)
		case l.by == bySkip:
			ended = append(ended, c.catch(l, yes))
		default:
			failed = append(failed, l)
		}
	}
	c.now = c.join(base, ended...)
	if c.now.live() {
		c.out = append(c.out, failed...) // the test has failed, whatever comes next
		return true
	}
	for _, l := range failed {
		ended = append(ended, flow{l.flow.paths, l.flow.env.push()})
	}
	c.now = c.join(base, ended...)
	return true
}

// started reads a call on a handle of the running test that starts a test in it
// or registers code for its end.
func (r *reading) started(c call) *graph.Value {
	c.receiver = r.receiver(c.at)
	if !c.subtest() && !c.registers() {
		return nil
	}
	return r.made(c.at, "id")
}
