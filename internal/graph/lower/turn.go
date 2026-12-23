package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// turn is a condition that sent a path its way. Unlike a choice it stays when
// nothing holds the value any more. Without a value it stands for the turns of
// paths that became one.
type turn struct {
	of      *graph.Value
	truth   bool
	before  *turn
	share   float64 // of the ways that lead on from before, those that this one stands for
	unseen  bool    // only code that is not in the source decides it
	unnamed bool    // it is no condition that the test states
}

// anyTurn stands for all ways that lead on from the start.
var anyTurn = &turn{share: 1}

// doubts says that a path came its way by what only unseen code decides. The source
// shows neither that the test can go this way nor that it cannot.
func (t *turn) doubts() bool {
	for ; t != nil; t = t.before {
		if t.unseen {
			return true
		}
	}
	return false
}

func (t *turn) is(o *turn) bool {
	return t == o || t != nil && o != nil && t.of != nil && t.of == o.of && t.truth == o.truth
}

func (t *turn) same(o *turn) bool {
	for t != o {
		if !t.is(o) {
			return false
		}
		t, o = t.before, o.before
	}
	return true
}

// list has the turns in the order in which they came.
func (t *turn) list() (out []*turn) {
	for ; t != nil; t = t.before {
		out = append(out, t)
	}
	slices.Reverse(out)
	return out
}

// or is the turn of a path that stands for two. If they are all the ways that lead on
// from where they parted, what decided between them does not matter any more.
func (t *turn) or(o *turn) *turn {
	if t.same(o) {
		return t
	}
	x, y, n := t.list(), o.list(), 0
	for n < min(len(x), len(y)) && x[n].is(y[n]) {
		n++
	}
	out := &turn{}
	if n > 0 {
		out.before = x[n-1]
	}
	for _, rest := range [][]*turn{x[n:], y[n:]} {
		share := 1.0
		for _, u := range rest {
			share, out.unseen = share*u.share, out.unseen || u.unseen
		}
		out.share += share
	}
	switch b := out.before; {
	case out.share < 1:
		return out
	case b == nil:
		return anyTurn
	case b.of == nil && !b.unnamed && !b.unseen && b.share == 1:
		return b
	}
	out.share, out.unseen = 1, false
	return out
}

// without forgets a condition that turned out to be what a check states.
func (t *turn) without(guard *graph.Value) *turn {
	switch {
	case t == nil:
		return nil
	case t.of != nil && t.of == guard:
		return t.before
	}
	before := t.before.without(guard)
	if before == t.before {
		return t
	}
	out := *t
	out.before = before
	return &out
}

// named skips the turns that the test states no condition for.
func (t *turn) named() *turn {
	for t != nil && t.unnamed {
		t = t.before
	}
	return t
}

// turn is what sends a path to one side of a condition that the source leaves open.
func (w *state) turn(guard *graph.Value, truth bool, before *turn) *turn {
	return &turn{of: guard, truth: truth, before: before, share: 0.5, unnamed: guard == nil, unseen: !w.goesBothWays(guard)}
}

// goesBothWays says that the source shows both outcomes of a condition: it reads
// what differs by its nature, and nothing else that is open.
func (w *state) goesBothWays(v *graph.Value) bool {
	return varying{w, map[*graph.Value]variation{}}.of(v) == varies
}

// variation is what the source shows of a value: what it is, that it differs from
// run to run or from round to round, or neither.
type variation int

const (
	settled variation = iota
	varies
	unseen
)

type varying struct {
	*state
	known map[*graph.Value]variation
}

func (w varying) of(v *graph.Value) variation {
	if v == nil {
		return unseen
	}
	is, ok := w.known[v]
	if !ok {
		w.known[v] = unseen // what depends on itself
		is = w.read(v)
		w.known[v] = is
	}
	return is
}

func (w varying) read(v *graph.Value) variation {
	known, from := w.about[v], w.someOf[v]
	switch {
	case known.literal != nil:
		return settled
	case known.stands != nil:
		return w.of(known.stands)
	case known.counts:
		return w.all(v.Deps, varies)
	case v.Kind == expressionKind || v.Kind == "conversion":
		return w.all(v.Args, settled)
	case v.Ambient:
		return varies
	case from != nil && v.Kind == "member" && v.Name == "item":
		return w.all([]*graph.Value{from}, varies)
	case v.Kind == collectionKind || v.Kind == pairKind:
		return w.all(v.Args, settled)
	case v.SizeOf != nil:
		return w.of(v.SizeOf)
	case v.Origin != nil && v.Origin.Production && !v.Origin.Unknown:
		return varies
	case v.Origin != nil && v.Origin.Returned != nil:
		return w.of(v.Origin.Returned)
	case v.Origin != nil && v.Origin.Pure && !v.Origin.Unknown:
		return w.all(v.Origin.Arguments, settled)
	}
	return unseen
}

// all is the variation of what is made of several values. It is least if they are
// all settled.
func (w varying) all(from []*graph.Value, least variation) variation {
	for _, v := range from {
		least = max(least, w.of(v))
	}
	return least
}
