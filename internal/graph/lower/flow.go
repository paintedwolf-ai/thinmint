package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A path is one way through the test up to a point. Paths share the events they
// have in common.
type path struct {
	last      *event
	known     *choice
	defers    *deferred
	seen      int      // stands for the checks and exits so far, in order
	pending   *waiting // the exits that wait while cleanup runs
	unknown   bool     // the path may not be possible from some point on
	failed    int      // the innermost arm in which a failure was recorded that lets the test go on
	swallowed bool     // a handler took a failed check
	handled   bool     // a handler took a failure
	turned    *turn
}

// turn is a condition that sent a path its way. Unlike a choice it stays when
// nothing holds the value any more.
type turn struct {
	of     *graph.Value
	truth  bool
	before *turn
}

// anyTurn stands for the turns of paths that became one though they differ.
var anyTurn = &turn{}

func (t *turn) same(o *turn) bool {
	for t != o {
		if t == nil || o == nil || t.of != o.of || t.truth != o.truth {
			return false
		}
		t, o = t.before, o.before
	}
	return true
}

func (t *turn) or(o *turn) *turn {
	if t.same(o) {
		return t
	}
	return anyTurn
}

// without forgets a condition that turned out to be what a check states.
func (t *turn) without(guard *graph.Value) *turn {
	switch {
	case t == nil || t == anyTurn:
		return t
	case t.of == guard:
		return t.before
	}
	return &turn{t.of, t.truth, t.before.without(guard)}
}

// turnedBefore returns what makes every path forget the conditions that it takes
// from now on. The parts of a condition are no conditions of their own.
func (f *flow) turnedBefore() func() {
	if !f.live() || slices.ContainsFunc(f.paths, func(p path) bool { return !p.turned.same(f.paths[0].turned) }) {
		return func() {}
	}
	was := f.paths[0].turned
	return func() {
		for i := range f.paths {
			f.paths[i].turned = was
		}
	}
}

// event is something that happened on a path: a *graph.Check, *graph.Operation,
// *graph.Region, *graph.Visit, *graph.Exit, a caught exit, a graph.Span, or
// what happened on either of two paths.
type event struct {
	before *event
	depth  int
	what   any
}

type either [2]*event

func (e *event) then(what any) *event {
	if e == nil {
		return &event{what: what, depth: 1}
	}
	return &event{e, e.depth + 1, what}
}

// or is the history of two paths that became one, after what they share.
func (e *event) or(o *event) *event {
	if e == o {
		return e
	}
	a, b := e, o
	for a != b {
		if b == nil || a != nil && a.depth >= b.depth {
			a = a.before
		} else {
			b = b.before
		}
	}
	return a.then(either{e, o})
}

// caught marks an earlier exit of the path as stopped by a handler, or replaced
// by an exit of the cleanup it ran.
type caught struct{ exit *graph.Exit }

// choice is what holds on one path only: the truth of a condition, or which
// value a joined value is.
type choice struct {
	before *choice
	of, is *graph.Value
	truth  bool
}

// flow is every path that is at one point, with the values they share. Without
// a path the point is not reached, and the code there is still read.
type flow struct {
	paths []path
	env   *env
}

func (f flow) live() bool { return len(f.paths) > 0 }

// history numbers sequences of events, so that two paths have the same number
// exactly if they saw the same events.
type history struct {
	next map[[2]int]int
	ids  map[any]int
}

func newHistory() *history { return &history{next: map[[2]int]int{}, ids: map[any]int{}} }

func (h *history) after(seen int, what any) int {
	id, ok := h.ids[what]
	if !ok {
		id = len(h.ids) + 1
		h.ids[what] = id
	}
	key := [2]int{seen, id}
	n, ok := h.next[key]
	if !ok {
		n = len(h.next) + 1
		h.next[key] = n
	}
	return n
}

// record adds an event to every path of the current flow.
func (w *state) record(what any) {
	for i := range w.now.paths {
		w.recordOn(&w.now.paths[i], what)
	}
}

func (w *state) recordOn(p *path, what any) {
	p.last = p.last.then(what)
	switch what.(type) {
	case *graph.Check, *graph.Exit, caught:
		p.seen = w.history.after(p.seen, what)
		w.changed(nil)
	}
}

func (p *path) choose(c choice) {
	c.before = p.known
	p.known = &c
}

// on returns what a value is on this path.
func (p *path) on(v *graph.Value) *graph.Value {
	for v != nil && v.Kind == joinKind {
		c := p.choiceOf(v)
		if c == nil || c.is == nil {
			return v
		}
		v = c.is
	}
	return v
}

func (p *path) choiceOf(v *graph.Value) *choice {
	for c := p.known; c != nil; c = c.before {
		if c.of == v {
			return c
		}
	}
	return nil
}

// likeness is all that a fact or later code can tell paths apart by.
type likeness struct {
	seen, known        int
	defers             *deferred
	pending            *waiting
	unknown            bool
	failed             int
	swallowed, handled bool
}

func (m *memory) likeness(p path, known int) likeness {
	return likeness{p.seen, known, p.defers, p.pending, p.unknown, p.failed, p.swallowed, p.handled}
}

// merging makes one path of those that nothing later can tell apart.
type merging struct{ *state }

// merge keeps one of several paths that nothing can tell apart. Without room
// for the rest, the paths become unknown.
func (w merging) merge(f flow) flow {
	if len(f.paths) < 2 {
		return f
	}
	at := map[likeness]int{}
	out := f.paths[:0:0]
	for _, p := range f.paths {
		p.known = w.relevant(f.env, p.known)
		k := w.likeness(p, w.numberOf(p.known, nil))
		if i, ok := at[k]; ok {
			out[i].last, out[i].turned = out[i].last.or(p.last), out[i].turned.or(p.turned)
			continue
		}
		at[k] = len(out)
		out = append(out, p)
	}
	for n := 0; n != len(out); {
		n = len(out)
		out = w.settle(out)
	}
	w.most = max(w.most, len(out))
	if len(out) > maxPaths {
		w.full = true
		w.unknown(unknown{reason: "path limit", at: w.statement, extent: graph.VariableExtent})
	}
	if w.full {
		out = w.collapse(out)
	}
	return flow{out, f.env}
}

// collapse makes one path of all that can go on together. It holds what they
// all did, and is unknown because each of them did more.
func (w merging) collapse(paths []path) []path {
	type group struct {
		defers  *deferred
		pending *waiting
	}
	at := map[group]int{}
	out := paths[:0:0]
	for _, p := range paths {
		k := group{p.defers, p.pending}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, p)
			continue
		}
		o := &out[i]
		if o.seen != p.seen {
			o.unknown = true
			o.seen = w.history.after(min(o.seen, p.seen), max(o.seen, p.seen))
		}
		o.last, o.known = o.last.or(p.last), shared(o.known, p.known)
		o.unknown, o.failed = o.unknown || p.unknown, min(o.failed, p.failed)
		o.turned = o.turned.or(p.turned)
		o.swallowed, o.handled = o.swallowed && p.swallowed, o.handled || p.handled
	}
	return out
}

// shared keeps the choices that two paths have in common.
func shared(a, b *choice) *choice {
	type kind struct {
		of, is *graph.Value
		truth  bool
	}
	same, on := map[*choice]bool{}, map[kind]bool{}
	for c := b; c != nil; c = c.before {
		same[c], on[kind{c.of, c.is, c.truth}] = true, true
	}
	var kept []*choice
	c := a
	for ; c != nil && !same[c]; c = c.before {
		if on[kind{c.of, c.is, c.truth}] {
			kept = append(kept, c)
		}
	}
	for _, k := range slices.Backward(kept) {
		c = &choice{c, k.of, k.is, k.truth}
	}
	return c
}

// settle makes one path of two that differ only in the truth of one condition.
// Together they say nothing about it.
func (w merging) settle(paths []path) []path {
	at := map[likeness]int{}
	out := paths[:0:0]
next:
	for _, p := range paths {
		keys := []likeness{}
		for c := p.known; c != nil; c = c.before {
			if c.is != nil || c.join() {
				continue
			}
			k := w.likeness(p, w.numberOf(p.known, c))
			if i, ok := at[k]; ok {
				if o := out[i].choiceOf(c.of); o != nil && o.truth != c.truth {
					out[i].known = without(out[i].known, o)
					out[i].last, out[i].turned = out[i].last.or(p.last), out[i].turned.or(p.turned)
					continue next
				}
			}
			keys = append(keys, k)
		}
		for _, k := range keys {
			at[k] = len(out)
		}
		out = append(out, p)
	}
	return out
}

func (c *choice) join() bool { return c.of != nil && c.of.Kind == joinKind }

func without(c, drop *choice) *choice {
	if c == drop {
		return c.before
	}
	return &choice{without(c.before, drop), c.of, c.is, c.truth}
}

// relevant drops the choices about values that nothing holds any more.
func (m *memory) relevant(e *env, c *choice) *choice {
	var kept []*choice
	dropped := false
	for x := c; x != nil; x = x.before {
		if m.held(e, x.of) {
			kept = append(kept, x)
		} else {
			dropped = true
		}
	}
	if !dropped {
		return c
	}
	var out *choice
	for _, x := range slices.Backward(kept) {
		out = &choice{out, x.of, x.is, x.truth}
	}
	return out
}

// numberOf gives equal lists of choices the same number. The truth of open is
// left out.
func (m *memory) numberOf(c, open *choice) int {
	n := 0
	var list []*choice
	for ; c != nil; c = c.before {
		list = append(list, c)
	}
	for _, x := range slices.Backward(list) {
		if x == open {
			n = m.choices.after(n, x.of)
		} else {
			n = m.choices.after(n, [3]any{x.of, x.is, x.truth})
		}
	}
	return n
}

// join brings flows back together. A binding that differs becomes a joined
// value, and each path remembers which one it has.
func (w *state) join(base *env, flows ...flow) flow {
	live := slices.DeleteFunc(slices.Clone(flows), func(f flow) bool { return !f.live() })
	switch len(live) {
	case 0:
		if len(flows) == 0 {
			return flow{env: base}
		}
		return flow{env: flows[0].env}
	case 1:
		return merging{w}.merge(live[0])
	}
	out := flow{env: base.push()}
	first := make([]int, len(live)) // where the paths of each flow start
	for i, f := range live {
		first[i] = len(out.paths)
		out.paths = append(out.paths, f.paths...)
	}
	values := make([]*graph.Value, len(live))
	apart := len(out.paths) <= maxPaths // otherwise the paths become one, which knows no choice
	for _, s := range changedSlots(base, live) {
		one, same := (*graph.Value)(nil), true
		for i, f := range live {
			if values[i] = f.env.get(s); f.env.unset(s) {
				continue
			}
			if one == nil {
				one = values[i]
			}
			same = same && values[i] == one
		}
		if same {
			if one != base.get(s) {
				w.put(out.env, s, one)
			}
			continue
		}
		v := w.joined(values)
		w.put(out.env, s, v)
		if !apart {
			continue
		}
		for i, is := range values {
			end := len(out.paths)
			if i+1 < len(live) {
				end = first[i+1]
			}
			for j := first[i]; j < end; j++ {
				out.paths[j].choose(choice{of: v, is: is})
			}
		}
	}
	return merging{w}.merge(out)
}

// joinKind is the kind of a value that differs between paths.
const joinKind = "join"

func (w *state) joined(values []*graph.Value) *graph.Value {
	v := &graph.Value{Kind: joinKind, Unknown: true}
	for _, x := range values {
		if x == nil {
			continue
		}
		if len(v.Deps) == 0 {
			v.Span, v.Raw, v.Type = x.Span, x.Raw, x.Type
		}
		if x.Type != v.Type {
			v.Type = ""
		}
		if !slices.Contains(v.Deps, x) {
			v.Deps = append(v.Deps, x)
		}
	}
	return w.keep(v)
}

// split sends each path to the side that a condition has on it. A path on which
// it is not known goes to both.
func (w *state) split(guard *graph.Value) (yes, no flow) {
	yes.env, no.env = w.now.env.push(), w.now.env.push()
	if guard == nil {
		yes.paths, no.paths = slices.Clone(w.now.paths), slices.Clone(w.now.paths)
		return yes, no
	}
	for _, p := range w.now.paths {
		is, known := w.truth(&p, guard)
		if !known {
			a, b := p, p
			a.choose(choice{of: guard, truth: true})
			b.choose(choice{of: guard})
			a.turned, b.turned = &turn{guard, true, p.turned}, &turn{guard, false, p.turned}
			yes.paths, no.paths = append(yes.paths, a), append(no.paths, b)
			continue
		}
		if composed(guard) {
			p.turned = &turn{guard, is, p.turned} // its parts have decided it
		}
		if is {
			yes.paths = append(yes.paths, p)
		} else {
			no.paths = append(no.paths, p)
		}
	}
	if of, held := w.verdict(guard); of != nil && of.check != nil {
		failed := &no
		if !held {
			failed = &yes
		}
		w.failedOn(failed, of.check)
	}
	return yes, no
}

// failedOn notes on every path of a flow that a check failed and the test went
// on.
func (w *state) failedOn(f *flow, c *graph.Check) {
	if !f.live() || c.Fatal {
		return
	}
	outer := w.now
	w.now = *f
	w.recordFailure(c.Span, c)
	*f, w.now = w.now, outer
}

// fork starts a region whose end joins several flows, and returns the values
// that all of them start from.
func (w *state) fork() *env {
	base := w.now.env
	w.now.env = base.push()
	return base
}

// sometimes runs code that not every path of the region reaches.
func (w *state) sometimes(run func()) {
	before := w.conditional
	w.conditional = true
	run()
	w.conditional = before
}
