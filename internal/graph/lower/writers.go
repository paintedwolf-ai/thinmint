package lower

import (
	"cmp"
	"math"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// writer is what may have changed a place: one call, or a value that depends on
// several.
type writer struct {
	all  *graph.Value
	last *graph.Value // the call that was last
	at   int          // and when it was
}

// way is how a loss leads back to those before it.
type way struct {
	up     *loss // the last one that every path before it has, or nil
	jump   *loss // up, or one further back, so that a long way takes few steps
	steps  int
	own    *writer // what wrote after up
	behind *writer // what wrote after jump
}

// newLoss puts a loss behind others.
func (w *ways) newLoss(by *graph.Value, before ...*loss) *loss {
	w.cost.Work += valueCost + len(before)
	if w.overBudget() {
		return nil
	}
	l := &loss{at: w.tick(), by: by, before: before, ways: w}
	for i, b := range before {
		if i == 0 {
			l.up = b
		} else {
			l.up = shared(l.up, b)
		}
	}
	l.steps, l.jump = l.up.far()+1, l.up
	if up := l.up; up != nil && up.jump != nil && up.far()-up.jump.far() == up.jump.far()-up.jump.jump.far() {
		l.jump = up.jump.jump
	}
	return l
}

// far is the number of losses on the way back.
func (l *loss) far() int {
	if l == nil {
		return 0
	}
	return l.steps
}

func (l *loss) when() int {
	if l == nil {
		return 0
	}
	return l.at
}

// shared is the last loss that both have on their way back.
func shared(a, b *loss) *loss {
	for a != b {
		if a.far() < b.far() {
			a, b = b, a
		}
		switch {
		case a.far() == b.far() && a.jump != b.jump:
			a, b = a.jump, b.jump
		case a.far() == b.far():
			a, b = a.up, b.up
		case a.jump.far() >= b.far():
			a = a.jump
		default:
			a = a.up
		}
	}
	return a
}

// between lists what wrote after one point and before another, the last first.
func (l *loss) between(after, before int) []writer {
	var out []writer
	for x := l; x.when() > after; {
		switch {
		case x.jump.when() >= before:
			x = x.jump
			continue
		case x.at < before && x.jump.when() >= after:
			out = append(out, x.sinceJump())
			x = x.jump
			continue
		case x.at < before && x.up.when() >= after:
			out = append(out, x.sinceUp())
		case x.by == nil:
			out = append(out, x.onPaths(max(after, x.up.when()), before)...)
		case x.at < before:
			out = append(out, writer{x.by, x.by, x.at})
		}
		x = x.up
	}
	return slices.DeleteFunc(out, func(o writer) bool { return o.all == nil })
}

// onPaths does so for the paths that come together in a loss.
func (l *loss) onPaths(after, before int) []writer {
	var out []writer
	for _, b := range l.before {
		for _, by := range b.between(after, before) {
			if !slices.Contains(out, by) {
				out = append(out, by)
			}
		}
	}
	lastFirst(out)
	return out
}

func lastFirst(all []writer) {
	slices.SortStableFunc(all, func(a, b writer) int { return cmp.Compare(b.at, a.at) })
}

func (l *loss) sinceUp() writer {
	if l.by != nil {
		return writer{l.by, l.by, l.at}
	}
	if l.own == nil {
		by := l.ways.together(l.onPaths(l.up.when(), math.MaxInt))
		l.own = &by
	}
	return *l.own
}

// sinceJump is made of two smaller ones, so that all of them together grow with
// the number of losses.
func (l *loss) sinceJump() writer {
	if l.jump == l.up {
		return l.sinceUp()
	}
	if l.behind == nil {
		by := l.ways.together([]writer{l.sinceUp(), l.up.sinceJump(), l.up.jump.sinceJump()})
		l.behind = &by
	}
	return *l.behind
}

// together is one value for several writers.
func (w *ways) together(parts []writer) writer {
	parts = slices.DeleteFunc(parts, func(p writer) bool { return p.all == nil })
	switch len(parts) {
	case 0:
		return writer{}
	case 1:
		return parts[0]
	}
	first := parts[0]
	v := &graph.Value{Span: first.last.Span, Kind: "id", Unknown: true, ValueMutation: graph.ValueMutation{PossibleWriter: first.last.Origin}}
	for _, p := range parts {
		v.Deps = append(v.Deps, p.all)
	}
	return writer{w.keep(v), first.last, first.at}
}
