package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Why control leaves a region. Every way of writing an exit gives one of these.
const (
	byReturn   = "return"
	byBreak    = "break"
	byContinue = "continue"
	byThrow    = "throw"
	byFailure  = "fail" // a failure that the framework raises
	bySkip     = "skip"
	byEnd      = "end" // the process ends, and nothing runs after it
)

// target is what an exit can leave: a function, a loop, a block or the test.
type target struct {
	node  syntax.Node
	frame *frame
	// what the target takes
	breaks, continues bool
}

// leaving is the flow that leaves through one exit. It passes each region
// around it until one of them takes it.
type leaving struct {
	by      string
	to      *target // for a transfer
	exit    *graph.Exit
	flow    flow
	value   *graph.Value // what is returned or thrown
	failure failure
	settled bool // no handler can stop it
}

// failure is what is known of something thrown.
type failure struct {
	types     []resolve.Identity // it is one of these, or something below them
	assertion bool               // a check or a failing call of the framework raised it
	unknown   bool               // it may be anything
}

func (l *leaving) thrown() bool {
	return (l.by == byThrow || l.by == byFailure || l.by == bySkip) && !l.settled
}

// leave ends the current paths. The code that follows is still read, and is not
// reached.
func (w *walker) leave(l leaving, at syntax.Node) {
	l.exit = &graph.Exit{Kind: l.by, Region: w.region, Span: w.span(at), Order: w.nextOrder(), Unconditional: !w.conditional, Certain: true}
	w.region.Exits = append(w.region.Exits, l.exit)
	w.test.Exits = append(w.test.Exits, l.exit)
	switch {
	case l.to == nil || l.to == w.ends:
		w.record(l.exit)
	case l.by == byFailure:
		w.recordFailure(at, nil) // the caller goes on
	}
	w.depart(l)
}

// recordFailure notes a failure after which the test goes on. It has no order,
// because it ends nothing.
func (w *walker) recordFailure(at syntax.Node, check *graph.Check) {
	w.now.paths = slices.Clone(w.now.paths)
	w.record(&graph.Exit{Kind: byFailure, Region: w.region, Span: w.span(at), Check: check, Unconditional: !w.conditional})
	for i := range w.now.paths {
		w.now.paths[i].failed = true
	}
}

func (w *walker) depart(l leaving) {
	l.flow = w.now
	if w.now.live() {
		w.out = append(w.out, l)
	}
	w.now = flow{env: w.now.env.push()}
}

// mayLeave keeps a second flow, on which the operation did not complete. That
// matters only where something looks at how the region is left. The condition
// that calls complete holds for every other path, and is not repeated.
func (w *walker) mayLeave(l leaving, at syntax.Node, check *graph.Check) {
	if w.watched == 0 || !w.now.live() || w.version == w.raisedAt && l.failure.unknown {
		return
	}
	if l.failure.unknown {
		w.raisedAt = w.version
	}
	l.exit = &graph.Exit{Kind: l.by, Region: w.region, Span: w.span(at), Check: check, Implicit: check == nil}
	l.flow = flow{slices.Clone(w.now.paths), w.now.env}
	for i := range l.flow.paths {
		p := &l.flow.paths[i]
		p.last = &event{p.last, l.exit}
		p.seen = w.history.after(p.seen, l.exit)
	}
	w.out = append(w.out, l)
	w.now.env = w.now.env.push()
}

// changed notes that a handler could tell the next exit from the one before. A
// variable that ends with the region a handler belongs to makes no difference.
func (w *walker) changed(s *slot) {
	if s != nil && s.frame != nil && w.watching.Valid() && s.name.Scope.Valid() && within(s.name.Scope, w.watching) {
		return
	}
	w.version++
}

// exits runs code and returns how it is left, apart from reaching its end.
func (w *walker) exits(run func()) []leaving {
	outer := w.out
	w.out = nil
	run()
	inner := w.out
	w.out = outer
	return inner
}

// watch is exits for code whose operations may fail in a way that matters.
func (w *walker) watch(at syntax.Node, run func()) []leaving {
	before, version := w.watching, w.raisedAt
	w.watched++
	w.watching, w.raisedAt = at, -1
	out := w.exits(run)
	w.watched--
	w.watching, w.raisedAt = before, version
	return out
}

// take brings the exits that want this target back into the current flow, and
// lets the others leave.
func (w *walker) take(base *env, out []leaving, wants func(*leaving) bool) {
	flows := []flow{w.now}
	for _, l := range out {
		if wants(&l) {
			flows = append(flows, l.flow)
		} else {
			w.out = append(w.out, l)
		}
	}
	w.now = w.join(base, flows...)
}

// cleanup runs code on every way out of a region, once. Each path remembers the
// exit that waits. An exit of the code itself takes its place.
func (w *walker) cleanup(base *env, out []leaving, run func()) {
	flows := []flow{w.now}
	var ended []leaving
	for i := range out {
		l := &out[i]
		if l.by == byEnd {
			ended = append(ended, *l)
			continue
		}
		f := flow{slices.Clone(l.flow.paths), l.flow.env}
		for j := range f.paths {
			f.paths[j].pending = l
		}
		flows = append(flows, f)
	}
	w.now = w.join(base, flows...)
	inner := w.exits(run)
	for _, l := range inner {
		for i := range l.flow.paths {
			p := &l.flow.paths[i]
			if p.pending != nil && !p.pending.settled {
				w.recordOn(p, caught{p.pending.exit})
				p.pending = nil
			}
		}
		w.out = append(w.out, l)
	}
	w.out = append(w.out, ended...)
	w.resume(out)
}

// resume lets the exits that waited go on.
func (w *walker) resume(out []leaving) {
	after := w.now
	w.now = flow{env: after.env.push()}
	byExit := map[*leaving][]path{}
	for _, p := range after.paths {
		waiting := p.pending
		p.pending = nil
		if waiting == nil {
			w.now.paths = append(w.now.paths, p)
			continue
		}
		byExit[waiting] = append(byExit[waiting], p)
	}
	for i := range out {
		if paths := byExit[&out[i]]; paths != nil {
			l := out[i]
			l.flow = flow{paths, after.env.push()}
			w.out = append(w.out, l)
		}
	}
}
