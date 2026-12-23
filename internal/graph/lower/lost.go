package lower

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// loss says that code may have changed every member that an object had at some
// point. A member gets its unknown value when it is next read, so a call costs
// the same however many members the object has.
type loss struct {
	at     int // after which point of the walk a member is known again
	by     *graph.Value
	before []*loss // on other paths there can be several
	values map[lostValue]*graph.Value
	state  *state
}

type lostValue struct {
	slot *slot
	was  *graph.Value
}

// lossOf is the slot that has the last loss of an object.
func (m *memory) lossOf(object *graph.Value) *slot {
	s := m.losses[object]
	if s == nil {
		s = &slot{at: m.nextSlot(), object: object, ofLoss: true}
		m.losses[object] = s
	}
	return s
}

// loseAll makes every member that an object has here unknown.
func (w *state) loseAll(object, by *graph.Value) {
	if len(w.byObject[object]) == 0 {
		return
	}
	s := w.lossOf(object)
	l := &loss{at: w.tick(), by: by, values: map[lostValue]*graph.Value{}, state: w}
	if last := w.now.env.cell(s).loss; last != nil {
		l.before = []*loss{last}
	}
	w.now.env.lose(s, l)
	w.changed(s)
}

// tick is the next point of the walk.
func (m *memory) tick() int {
	m.ticks++
	return m.ticks
}

// value is what a member is after a loss, from a point on and with what it was
// before.
func (l *loss) value(s *slot, was *graph.Value, from int) *graph.Value {
	key := lostValue{s, was}
	if v := l.values[key]; v != nil {
		return v
	}
	writers := l.writers(from)
	v := &graph.Value{Span: writers[0].Span, Kind: "id", Raw: s.title(), Type: was.Type, Unknown: true, PossibleWriter: writers[0].Origin, Deps: append(writers, was)}
	l.values[key] = l.state.keep(v)
	l.state.about[v] = about{stands: true, was: was}
	return v
}

// writers lists what may have changed the members after a point, the last first.
func (l *loss) writers(from int) []*graph.Value {
	seen := map[*loss]bool{}
	var all []*loss
	for todo := []*loss{l}; len(todo) > 0; {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[x] || x.at <= from {
			continue
		}
		seen[x] = true
		if x.by != nil {
			all = append(all, x)
		}
		todo = append(todo, x.before...)
	}
	if len(all) == 0 { // known again on one path, and lost before that on another
		for x := l; ; x = x.before[0] {
			if x.by != nil {
				return []*graph.Value{x.by}
			}
		}
	}
	slices.SortFunc(all, func(a, b *loss) int { return cmp.Compare(b.at, a.at) })
	out := make([]*graph.Value, len(all))
	for i, x := range all {
		out[i] = x.by
	}
	return out
}

// joinLoss gives a flow the losses of all that become one. What was lost on one
// path is not known on any.
func (w *state) joinLoss(into *env, s *slot, from ...*env) {
	var all []*loss
	for _, e := range from {
		if l := e.cell(s).loss; l != nil && !slices.Contains(all, l) {
			all = append(all, l)
		}
	}
	if len(all) == 0 || len(all) == 1 && into.cell(s).loss == all[0] {
		return
	}
	into.lose(s, &loss{at: w.tick(), before: all, values: map[lostValue]*graph.Value{}, state: w})
}

// widest is the one of several values that says all of them, if each of the
// others is what it was before code may have changed it.
func (w *state) widest(values ...*graph.Value) *graph.Value {
	for _, v := range values {
		if v == nil || w.about[v].was == nil {
			continue
		}
		earlier := map[*graph.Value]bool{}
		for x := v; x != nil && !earlier[x]; x = w.about[x].was {
			earlier[x] = true
		}
		if !slices.ContainsFunc(values, func(o *graph.Value) bool { return !earlier[o] }) {
			return v
		}
	}
	return nil
}
