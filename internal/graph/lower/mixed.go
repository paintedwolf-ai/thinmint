package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// wayOut is one way out for many operations that may throw anything. A handler
// could tell them apart only by what the variables hold, and by the calls that
// completed before. A variable that differs has a value that is one of several.
type wayOut struct {
	at    int // where the way out is among those of the region
	exit  *graph.Exit
	last  flow // where the last of the operations was
	cells map[*slot]*graph.Value
}

// more is the event that other calls may have completed.
type more struct{}

// mix adds the current point to the way out that is already there, if the same
// checks and exits came before both.
func (w *ways) mix() bool {
	m := w.mixing
	if m == nil || m.at >= len(w.out) || w.out[m.at].exit != m.exit || !slices.EqualFunc(m.last.paths, w.now.paths, alike) {
		return false
	}
	l := &w.out[m.at]
	for i, p := range w.now.paths {
		at := &l.flow.paths[i]
		if before := at.last.before; before == nil || before.what != (more{}) {
			at.last = before.then(more{}).then(m.exit)
		}
		at.turned = at.turned.or(p.turned)
		if p.known != m.last.paths[i].known {
			at.known = w.shared(at.known, p.known)
		}
	}
	for _, s := range changedSlots(m.last.env, []flow{w.now}) {
		w.mixIn(m, l.flow.env, s)
	}
	m.last = flow{slices.Clone(w.now.paths), w.now.env}
	w.now.env = w.now.env.push()
	return true
}

// mixIn lets a slot also hold what it holds now.
func (w *ways) mixIn(m *wayOut, into *env, s *slot) {
	if s.ofLoss {
		w.joinLoss(into, s, into, w.now.env)
		return
	}
	old, v := into.get(s), w.now.env.get(s)
	widest := w.widest(old, v)
	switch {
	case old == v && v != nil && s.frame != nil && s.losses != nil:
		w.put(into, s, v) // it is known again after what is lost now
	case old == v || w.now.env.unset(s):
	case into.unset(s):
		w.put(into, s, v)
	case widest != nil:
		w.put(into, s, widest)
	case old == nil || old != m.cells[s]:
		m.cells[s] = w.joined([]*graph.Value{old, v})
		w.put(into, s, m.cells[s])
	case v != nil && !slices.Contains(old.Deps, v):
		old.Deps = append(old.Deps, v) // v may be made of old, so a value can lead back to itself
		if s.losses != nil {
			w.put(into, s, old) // it is known again after what the object lost
		}
		if old.Type != v.Type {
			old.Type = ""
		}
		w.hold(holder{s, old}, v, 1)
	}
}

// alike says that nothing but the variables tells two points on a path apart.
func alike(a, b path) bool {
	return a.seen == b.seen && a.defers == b.defers && a.pending == b.pending && a.unknown == b.unknown &&
		a.failed == b.failed && a.swallowed == b.swallowed && a.handled == b.handled
}
