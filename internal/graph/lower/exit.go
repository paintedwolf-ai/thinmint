package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
	key   *graph.Value // key supplied on entering the current iteration
	item  *graph.Value // element supplied on entering the current iteration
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
	rethrow bool // re-raises the failure caught by the enclosing handler
	settled bool // no handler can stop it
	call    *graph.Operation
}

// threwCall marks the specific call visit whose implicit throw created this path.
type threwCall struct{ op *graph.Operation }

func (l *leaving) thrown() bool {
	return (l.by == byThrow || l.by == byFailure || l.by == bySkip) && !l.settled
}

// A process failure skips cleanup but is still a failed test path.
func (l leaving) kind() string {
	if l.by == byEnd {
		return byFailure
	}
	return l.by
}

// unless is an exit that goes on although a handler perhaps takes it. Its paths
// may then not be possible.
func (l leaving) unless(accepts verdict) leaving {
	if accepts == perhaps && l.exit.Certain {
		l.flow = l.flow.uncertainContinuation()
	}
	return l
}

// leave ends the current paths. The code that follows is still read, and is not
// reached.
func (w *ways) leave(l leaving, at syntax.Node) {
	l.exit = &graph.Exit{Kind: l.kind(), Region: w.region, Span: spanOf(at), Order: w.nextOrder(), Unconditional: !w.conditional, Certain: true}
	w.region.Exits = append(w.region.Exits, l.exit)
	w.test.Exits = append(w.test.Exits, l.exit)
	switch {
	case l.to == nil || l.to == w.ends:
		w.record(l.exit)
	case l.by == byFailure:
		w.recordFailure(spanOf(at), nil) // the caller goes on
	}
	w.depart(l)
}

// recordFailure notes a failure after which the test goes on. It has no order,
// because it ends nothing.
func (w *ways) recordFailure(at graph.Span, check *graph.Check) *graph.Exit {
	w.now.paths = slices.Clone(w.now.paths)
	ex := &graph.Exit{Kind: byFailure, Region: w.region, Span: at, Check: check, Unconditional: !w.conditional}
	w.record(ex)
	for i := range w.now.paths {
		w.now.paths[i].failed = w.level
	}
	return ex
}

func (w *ways) depart(l leaving) {
	l.flow = w.now
	if w.now.live() {
		w.out = append(w.out, l)
	}
	w.now = flow{env: w.now.env.push()}
}

// mayLeave keeps a second flow, on which the operation did not complete. That
// matters only where something looks at how the region is left. The condition
// that calls complete holds for every other path, and is not repeated.
func (w *ways) mayLeave(l leaving, at syntax.Node, check *graph.Check) {
	if w.watched == 0 || !w.now.live() || w.version == w.raisedAt && l.failure.unknown {
		return
	}
	if l.failure.unknown {
		w.raisedAt = w.version
	}
	anything := check == nil && l.by == byThrow && l.failure.unknown && l.value == nil
	if anything && w.mix() {
		return
	}
	before := flow{slices.Clone(w.now.paths), w.now.env}
	l.exit = &graph.Exit{Kind: l.kind(), Region: w.region, Span: spanOf(at), Check: check, Implicit: check == nil, Order: w.nextOrder()}
	l.flow = flow{slices.Clone(w.now.paths), w.now.env}
	for i := range l.flow.paths {
		p := &l.flow.paths[i]
		p.last = p.last.then(l.exit)
		if l.call != nil {
			p.last = p.last.then(threwCall{l.call})
		}
		p.seen = w.history.after(p.seen, l.exit)
	}
	w.out = append(w.out, l)
	w.now.env = w.now.env.push()
	if anything {
		w.mixing = &wayOut{at: len(w.out) - 1, exit: l.exit, last: before, cells: map[*slot]*graph.Value{}}
		w.out[w.mixing.at].flow.env = before.env.push()
	}
}

// changed notes that a handler could tell the next exit from the one before. A
// variable that ends with the region a handler belongs to makes no difference.
func (w *ways) changed(s *slot) {
	if s == nil || !w.unwatched(s) {
		w.version++
	}
}

// unwatched says that a variable ends with the code whose failures matter now.
func (w *ways) unwatched(s *slot) bool {
	return s.frame != nil && w.watching.Valid() && s.name.Scope.Valid() && within(s.name.Scope, w.watching)
}

// exits runs code and returns how it is left, apart from reaching its end.
func (w *ways) exits(run func()) []leaving {
	outer, mixing := w.out, w.mixing
	w.out, w.mixing = nil, nil
	run()
	inner := w.out
	w.out, w.mixing = outer, mixing
	return inner
}

// watch is exits for code whose operations may fail in a way that matters.
func (w *ways) watch(at syntax.Node, run func()) []leaving {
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
func (w *ways) take(base *env, out []leaving, wants func(*leaving) bool) {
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

// waiting is the exits that a path makes after the cleanup it is in, the
// innermost first. A path that only reached the end of a region has no exit.
type waiting struct {
	before *waiting
	exit   *leaving
	of     *cleaning
}

// leading is where a path goes after the cleanup. Exits that say nothing more
// about it than how and what they leave lead to the same place.
type leading struct {
	before  *waiting
	of      *cleaning
	exit    *leaving // one that says more
	by      string
	to      *target
	settled bool
}

func (w *waiting) leads() leading {
	switch {
	case w == nil:
		return leading{}
	case w.exit == nil:
		return leading{before: w.before, of: w.of, by: "end of the region"}
	}
	x := w.exit
	if x.value != nil || !x.settled && (len(x.failure.types)+len(x.failure.names) > 0 || x.exit.Check != nil) {
		return leading{before: w.before, of: w.of, exit: x}
	}
	return leading{before: w.before, of: w.of, by: x.by, to: x.to, settled: x.settled}
}

// cleaning is code that runs on every way out of a region, once.
type cleaning struct {
	out   []leaving // the exits that wait
	ended []leaving // those that nothing runs after
}

// cleanup runs code on every way out of a region. Each path remembers the exit
// that waits. An exit of the code itself takes its place.
func (w *ways) cleanup(base *env, out []leaving, run func()) {
	c := w.wait(base, out)
	w.proceed(c, w.exits(run))
}

// wait brings the ways out of a region together for the code that follows.
func (w *ways) wait(base *env, out []leaving) *cleaning {
	c := &cleaning{}
	for _, l := range out {
		if l.by == byEnd {
			c.ended = append(c.ended, l)
		} else {
			c.out = append(c.out, l)
		}
	}
	flows := []flow{c.push(w.now, nil)}
	for i := range c.out {
		flows = append(flows, c.push(c.out[i].flow, &c.out[i]))
	}
	w.now = w.join(base, flows...)
	return c
}

func (c *cleaning) push(f flow, l *leaving) flow {
	made := map[*waiting]*waiting{}
	f.paths = slices.Clone(f.paths)
	for i := range f.paths {
		p := &f.paths[i]
		if made[p.pending] == nil {
			made[p.pending] = &waiting{p.pending, l, c}
		}
		p.pending = made[p.pending]
	}
	return f
}

// proceed lets the exits that waited go on after the cleanup, which was itself
// left by inner.
func (w *ways) proceed(c *cleaning, inner []leaving) {
	for _, l := range inner {
		l.flow.paths = slices.Clone(l.flow.paths)
		for i := range l.flow.paths {
			p := &l.flow.paths[i]
			if x := p.pending.exit; x != nil && !x.settled {
				w.recordOn(p, caught{exit: x.exit})
			}
			p.pending = p.pending.before
		}
		w.out = append(w.out, l)
	}
	w.out = append(w.out, c.ended...)
	after := w.now
	w.now = flow{env: after.env.push()}
	byExit := map[*leaving][]path{}
	for _, p := range after.paths {
		x := p.pending.exit
		p.pending = p.pending.before
		byExit[x] = append(byExit[x], p)
	}
	w.now.paths = byExit[nil]
	for i := range c.out {
		if paths := byExit[&c.out[i]]; paths != nil {
			l := c.out[i]
			l.flow = flow{paths, after.env.push()}
			w.out = append(w.out, l)
		}
	}
}

// catch is the flow of a failure after it was caught.
func (w *ways) catch(l leaving, accepts verdict) flow {
	return w.catchWith(l, accepts, caught{})
}

func (w *ways) catchWith(l leaving, accepts verdict, by caught) flow {
	by.exit, by.goesOn = l.exit, w.region
	f := flow{slices.Clone(l.flow.paths), l.flow.env.push()} // the code that went on still reads the other
	for i := range f.paths {
		w.recordOn(&f.paths[i], by)
		if l.exit.Implicit && !l.exit.Certain {
			f.paths[i].doubted = true
		}
	}
	// A possible implicit throw keeps the path modeled (p.unknown stays false),
	// but checks reached only after catching it are marked doubted so they are
	// not proven to run. A doubtful catch of an explicit throw also marks the
	// path itself unknown.
	if accepts == perhaps && !l.exit.Implicit {
		return f.uncertainContinuation()
	}
	return f
}

// mayNotTake gives the reason why the paths on both sides of a handler are open.
func (w *ways) mayNotTake(at syntax.Node, onlyPaths bool) {
	w.tell(unknown{reason: "a handler that may not take what is thrown", at: at, extent: graph.VariableExtent, ofPath: onlyPaths})
}

// opens says that a handler leaves the paths of an exit open.
func (l leaving) opens(accepts verdict) bool {
	return accepts == perhaps && (l.exit.Certain || !l.exit.Implicit)
}

// swallow is catch for a handler that keeps a failed check from the test.
func (w *ways) swallow(l leaving, accepts verdict, handler *graph.Region) flow {
	f := w.catchWith(l, accepts, caught{handler: handler})
	for i := range f.paths {
		f.paths[i].handled = true
		f.paths[i].swallowed = f.paths[i].swallowed || l.exit.Check != nil
	}
	return f
}

// doubtful is a flow that may not be possible.
func (f flow) doubtful() flow {
	f.paths = slices.Clone(f.paths)
	for i := range f.paths {
		f.paths[i].unknown = true
	}
	return f
}

// uncertainContinuation leaves earlier checks alone. Later checks on these
// paths cannot establish that control reaches them.
func (f flow) uncertainContinuation() flow {
	f = f.doubtful()
	for i := range f.paths {
		f.paths[i].doubted = true
	}
	return f
}
