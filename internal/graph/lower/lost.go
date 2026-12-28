package lower

import (
	"math"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// loss says that code may have changed every member that an object had at some
// point, everything that is written outside the functions, or what one function
// writes there. A place gets its
// unknown value when it is next read, so a call costs the same however many
// places there are.
type loss struct {
	at     int // after which point of the walk a member is known again
	by     *graph.Value
	before []*loss // on other paths there can be several
	way
	values map[lostValue]*graph.Value
	spares map[spared]bool // the places that kept what they had
	ways   *ways
}

// spared is a place and since when it was known.
type spared struct {
	slot *slot
	from int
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
func (w *mutation) loseAll(object, by *graph.Value) {
	if w.loseViews(object, by, syntax.Node{}) || len(w.byObject[object]) == 0 && w.views[object] == nil {
		return
	}
	s := w.lossOf(object)
	w.loseAt(s, by)
	w.changed(s)
}

// loseAt puts a loss behind the last one of a slot.
func (w *state) loseAt(s *slot, by *graph.Value) {
	if last := w.now.env.cell(s).loss; last != nil {
		w.now.env.lose(s, w.newLoss(by, last))
		return
	}
	w.now.env.lose(s, w.newLoss(by))
}

// writings groups the places that share a history of potential writers.
type writings struct {
	slot   *slot
	places []*slot
}

func (m *memory) includeWrite(of *writings, p *slot) {
	if of.slot == nil {
		of.slot = &slot{at: m.nextSlot(), ofLoss: true, wrote: of}
	}
	of.places = append(of.places, p)
	p.also = &others{of.slot, p.also}
}

// loseWritten makes unknown what a function writes that was not entered.
func (w *state) loseWritten(s *summary, by *graph.Value) {
	of := w.wrote[s]
	if of == nil {
		of = &writings{}
		for _, binding := range s.writes {
			b := binding.Binding()
			if w.liveOwner(b) == w.globals {
				if p := w.frameSlot(w.globals, b); !slices.Contains(of.places, p) {
					w.includeWrite(of, p)
				}
			}
		}
		w.wrote[s] = of
	}
	for _, binding := range s.writes {
		b := binding.Binding()
		if owner := w.liveOwner(b); owner != nil && owner != w.globals {
			spread{w}.lose(w.slot(slot{frame: owner, name: b}), by)
		}
	}
	w.loseSame(of, by)
}

// loseSame loses the same places again.
func (w *state) loseSame(of *writings, by *graph.Value) {
	if len(of.places) == 0 || w.overBudget() {
		return
	}
	w.loseAt(of.slot, by)
	for _, p := range of.places {
		if p.fieldWrites == nil && p.first == nil && w.now.env.cell(p).slot == nil {
			spread{w}.lose(p, by) // nothing says yet what it was
		} else if p.written == 0 {
			p.written = w.tick()
		}
	}
	if slices.ContainsFunc(of.places, func(p *slot) bool { return !w.unwatched(p) }) {
		w.changed(nil)
	}
}

// tick is the next point of the walk.
func (m *memory) tick() int {
	m.ticks++
	return m.ticks
}

// loseOutside makes what is written outside the functions unknown, where no
// double can stand. A value that was known until now is lost at once, because the
// other code can read it. One that is unknown already waits until it is read.
func (w *state) loseOutside(by *graph.Value) {
	if w.overBudget() {
		return
	}
	var known []*slot
	places, changes := false, false
	for _, s := range w.byFrame[w.globals] {
		v, _, lost := w.now.env.last(s)
		if v == nil && (s.fieldWrites == nil || len(lost) == 0) || s.stood > 0 || !w.canChange(s) {
			continue
		}
		places, changes = true, changes || !w.unwatched(s)
		if lost == nil && (v.Was == nil || !v.Unknown) {
			known = append(known, s)
		}
	}
	if !places {
		return
	}
	w.loseAt(w.outside, by)
	for _, s := range known {
		w.now.env.get(s)
	}
	if changes {
		w.changed(nil)
	}
}

// canChange says that code which the walk does not see can write a variable
// outside the functions, because the test or the project does.
func (w *state) canChange(s *slot) bool {
	if s.written == 0 && s.changes == notAsked {
		s.changes = unwritten
		if w.Rewritten(s.name) {
			s.changes = mayChange
		}
	}
	return s.written > 0 || s.changes == mayChange
}

// losable gives the points between which a loss of a slot is one for a place that
// was known from some point on. Where code that nothing describes ran, a variable
// that nothing in the test or the project writes, or in which a double can stand,
// keeps what it has.
func (of *slot) losable(s *slot, from int) (after, before int) {
	switch {
	case s.object != nil || of.wrote != nil:
		return from, math.MaxInt
	case s.written == 0 && s.changes != mayChange:
		return 0, 0
	case s.stood > 0:
		return max(from, s.written), s.stood
	}
	return max(from, s.written), math.MaxInt
}

// reaches says that a place lost what it had from some point on. Each loss keeps
// a no, so that the next one asks only for itself.
func (l pending) reaches(s *slot, from int) bool {
	if s.object != nil {
		return true
	}
	after, before := l.of.losable(s, from)
	if after >= before || l.at <= after {
		return false
	}
	key, seen := spared{s, from}, map[*loss]bool{}
	for todo := []*loss{l.loss}; len(todo) > 0; {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[x] || x.at <= after || x.spares[key] {
			continue
		}
		if x.by != nil && x.at < before {
			return true
		}
		seen[x] = true
		todo = append(todo, x.before...)
	}
	if l.spares == nil {
		l.spares = map[spared]bool{}
	}
	l.spares[key] = true
	return false
}

// value is what a place is after losses, from a point on and with what it was
// before. The first of them is the last.
func value(lost []pending, s *slot, was *graph.Value, from int) *graph.Value {
	l, key := lost[0].loss, lostValue{s, was}
	if v := l.values[key]; v != nil {
		return v
	}
	var by []writer
	for _, p := range lost {
		by = append(by, p.between(p.of.losable(s, from))...)
	}
	lastFirst(by)
	if len(by) == 0 { // known again on one path, and lost before that on another
		x := l
		for x.by == nil {
			x = x.before[0]
		}
		by = []writer{{x.by, x.by, x.at}}
	}
	last := by[0].last
	v := &graph.Value{Span: last.Span, Kind: "id", Raw: s.title(), Unknown: true, ValueMutation: graph.ValueMutation{PossibleWriter: last.Origin}}
	for _, x := range by {
		v.Deps = append(v.Deps, x.all)
	}
	if was != nil {
		v.Type = was.Type
		v.Deps = append(v.Deps, was)
	}
	if l.values == nil {
		l.values = map[lostValue]*graph.Value{}
	}
	l.values[key] = l.ways.keep(v)
	v.Was = was
	return v
}

// pending is a loss that a place has not been read after, and the slot of it.
type pending struct {
	*loss
	of *slot
}

// joinLoss gives a flow the losses of all that become one. What was lost on one
// path is not known on any.
func (w *ways) joinLoss(into *env, s *slot, from ...*env) {
	var all []*loss
	for _, e := range from {
		if l := e.cell(s).loss; l != nil && !slices.Contains(all, l) {
			all = append(all, l)
		}
	}
	if len(all) == 0 || len(all) == 1 && into.cell(s).loss == all[0] {
		return
	}
	into.lose(s, w.newLoss(nil, all...))
}

// widest is the one of several values that says all of them, if each of the
// others is what it was before code may have changed it.
func (w *ways) widest(values ...*graph.Value) *graph.Value {
	for _, v := range values {
		if v == nil || v.Was == nil {
			continue
		}
		earlier := map[*graph.Value]bool{}
		for x := v; x != nil && !earlier[x]; x = x.Was {
			earlier[x] = true
		}
		if !slices.ContainsFunc(values, func(o *graph.Value) bool { return !earlier[o] }) {
			return v
		}
	}
	return nil
}
