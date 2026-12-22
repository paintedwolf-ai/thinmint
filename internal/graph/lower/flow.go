package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A path is one way through the test up to a point. Paths share the events they
// have in common.
type path struct {
	last    *event
	known   *choice
	defers  *deferred
	seen    int      // stands for the checks and exits so far, in order
	pending *leaving // the exit that waits while cleanup runs
	unknown bool     // the path may not be possible from some point on
	failed  bool     // a failure was recorded and the test goes on
}

// event is something that happened on a path: a *graph.Check, *graph.Operation,
// *graph.Region, *graph.Visit, *graph.Exit, a caught exit or a graph.Span.
type event struct {
	before *event
	what   any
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
func (w *walker) record(what any) {
	for i := range w.now.paths {
		w.recordOn(&w.now.paths[i], what)
	}
}

func (w *walker) recordOn(p *path, what any) {
	p.last = &event{p.last, what}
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

// merge keeps one of several paths that no fact and no later code can tell
// apart. Without room for the rest, the paths become unknown.
func (w *walker) merge(f flow) flow {
	if len(f.paths) < 2 {
		return f
	}
	type key struct {
		seen, known     int
		defers          *deferred
		pending         *leaving
		unknown, failed bool
	}
	at := map[key]int{}
	out := f.paths[:0:0]
	for _, p := range f.paths {
		known := w.relevant(f.env, p.known)
		k := key{p.seen, w.numberOf(known), p.defers, p.pending, p.unknown, p.failed}
		if i, ok := at[k]; ok {
			out[i].known = known
			continue
		}
		at[k] = len(out)
		out = append(out, p)
	}
	w.most = max(w.most, len(out))
	if len(out) > maxPaths {
		w.limit("path limit")
		out = out[:maxPaths:maxPaths]
		for i := range out {
			out[i].unknown = true
		}
	}
	return flow{out, f.env}
}

// relevant drops the choices about values that nothing holds any more.
func (w *walker) relevant(e *env, c *choice) *choice {
	var kept []*choice
	dropped := false
	for x := c; x != nil; x = x.before {
		if w.held(e, x.of) {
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

// numberOf gives equal lists of choices the same number.
func (w *walker) numberOf(c *choice) int {
	n := 0
	var list []*choice
	for ; c != nil; c = c.before {
		list = append(list, c)
	}
	for _, x := range slices.Backward(list) {
		n = w.choices.after(n, [3]any{x.of, x.is, x.truth})
	}
	return n
}

// join brings flows back together. A binding that differs becomes a joined
// value, and each path remembers which one it has.
func (w *walker) join(base *env, flows ...flow) flow {
	live := slices.DeleteFunc(slices.Clone(flows), func(f flow) bool { return !f.live() })
	switch len(live) {
	case 0:
		if len(flows) == 0 {
			return flow{env: base}
		}
		return flow{env: flows[0].env}
	case 1:
		return w.merge(live[0])
	}
	out := flow{env: base.push()}
	first := make([]int, len(live)) // where the paths of each flow start
	for i, f := range live {
		first[i] = len(out.paths)
		out.paths = append(out.paths, f.paths...)
	}
	for _, s := range changedSlots(base, live) {
		values := make([]*graph.Value, len(live))
		same := true
		for i, f := range live {
			values[i] = f.env.get(s)
			same = same && values[i] == values[0]
		}
		if same {
			if values[0] != base.get(s) {
				w.put(out.env, s, values[0])
			}
			continue
		}
		v := w.joined(values)
		w.put(out.env, s, v)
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
	return w.merge(out)
}

// joinKind is the kind of a value that differs between paths.
const joinKind = "join"

func (w *walker) joined(values []*graph.Value) *graph.Value {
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
func (w *walker) split(guard *graph.Value) (yes, no flow) {
	yes.env, no.env = w.now.env.push(), w.now.env.push()
	for _, p := range w.now.paths {
		is, known := w.truth(&p, guard)
		if !known {
			a, b := p, p
			a.choose(choice{of: guard, truth: true})
			b.choose(choice{of: guard})
			yes.paths, no.paths = append(yes.paths, a), append(no.paths, b)
		} else if is {
			yes.paths = append(yes.paths, p)
		} else {
			no.paths = append(no.paths, p)
		}
	}
	return yes, no
}
