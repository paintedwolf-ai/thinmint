package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// deferred is the chain of what a path runs when functions and blocks end.
type deferred struct {
	before *deferred
	code   *cleanupCode
}

type cleanupCode struct {
	order int
	until any // the frame, the target of the block, or afterTest
	run   func()
}

func (w *walker) deferUntilEnd(n syntax.Node) *graph.Value {
	run := w.atEnd(n.One(syntax.PartBody))
	code := &cleanupCode{w.nextOrder(), w.frame, func() { w.in("cleanup", n, true, run) }}
	if n.Attr(syntax.AttrUntil) == "block" {
		code.until = w.block
	}
	w.later(code)
	return nil
}

// later puts code on every path that is live here, for the end of something.
func (w *ways) later(code *cleanupCode) {
	chains := map[*deferred]*deferred{}
	for i := range w.now.paths {
		p := &w.now.paths[i]
		if chains[p.defers] == nil {
			chains[p.defers] = &deferred{p.defers, code}
		}
		p.defers = chains[p.defers]
	}
	w.changed(nil)
}

// runDeferred runs what the paths deferred until here, the last one first. Code
// that only some paths deferred runs on those.
func (w *walker) runDeferred(until any) {
	joins := merging{ways: &w.ways}
	var waiting []path
	for {
		var next *cleanupCode
		for _, p := range w.now.paths {
			if d := p.defers; d != nil && d.code.until == until && (next == nil || d.code.order > next.order) {
				next = d.code
			}
		}
		if next == nil {
			return
		}
		base := w.fork()
		// Keep waiting paths apart from those that may escape through a
		// deferred exit. Both are independent of the previous join result.
		rest, run := flow{paths: waiting[:0], env: base.push()}, flow{env: base.push()}
		for _, p := range w.now.paths {
			if p.defers != nil && p.defers.code == next {
				p.defers = p.defers.before
				run.paths = append(run.paths, p)
			} else {
				rest.paths = append(rest.paths, p)
			}
		}
		waiting = rest.paths
		w.now = run
		next.run()
		w.now = joins.join(base, rest, w.now)
	}
}
