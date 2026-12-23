package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// handed is what a call that was not entered was given. It is empty until what
// the call changes is lost, since the call does not change it by keeping it.
type handed struct {
	values []*graph.Value
	parts  []*graph.Value // what was read since from an object that may hold them: each may be one of them
}

// keeping is what a value may hold because a call that was not entered gave or
// changed it.
type keeping struct {
	own *handed // of the call that this is the result of
	of  []*handed
}

// and is what the value may hold after another call changed it.
func (k keeping) and(by keeping) keeping {
	if by.own != nil && !slices.Contains(k.of, by.own) {
		k.of = append(slices.Clone(k.of), by.own)
	}
	return k
}

func (k keeping) all() []*handed {
	if k.own == nil || slices.Contains(k.of, k.own) {
		return k.of
	}
	return append(slices.Clone(k.of), k.own)
}

// likenesses finds the objects that may be one and the same.
type likenesses struct {
	sharing map[*graph.Value][]*handed      // an object that was handed on or read back
	became  map[*graph.Value][]*graph.Value // the collections that took the place of one that changed
}

// hands notes what a call was given.
func (c call) hands(to *handed) {
	for _, v := range append(c.values(), c.receiver) {
		if v != nil && c.about[v].literal == nil && !slices.Contains([]string{"text", "number", "bool"}, v.Type) {
			to.values = append(to.values, v)
		}
	}
}

// nowKeeps changes what is noted about what a value may hold.
func (w *state) nowKeeps(v *graph.Value, change func(keeping) keeping) {
	known := w.about[v]
	known.keeps = change(known.keeps)
	w.about[v] = known
}

// partOf notes that a value was read from an object. If a call may have put
// something there, the value can be that, or be inside it.
func (w *state) partOf(v, object *graph.Value) {
	keeps := w.about[object].keeps
	all := keeps.all()
	if len(all) == 0 {
		return
	}
	for _, h := range all {
		w.shares(h, v)
		if h == keeps.own {
			w.shares(h, object) // a function can give back what it was given
		}
	}
	w.nowKeeps(v, func(k keeping) keeping { k.of = append(slices.Clone(k.of), all...); return k })
}

func (w *state) shares(h *handed, part *graph.Value) {
	if len(h.values) == 0 || slices.Contains(h.parts, part) {
		return
	}
	if len(h.parts) == 0 {
		for _, x := range w.handedOn(h) {
			w.alike.sharing[x] = append(w.alike.sharing[x], h)
		}
	}
	h.parts = append(h.parts, part)
	w.alike.sharing[part] = append(w.alike.sharing[part], h)
}

// handedOn lists what a call was given and all that is inside it now.
func (w *state) handedOn(h *handed) []*graph.Value {
	var out []*graph.Value
	for _, v := range h.values {
		out = append(out, w.since(v)...)
	}
	return append(out, spread{w}.inside(out)...)
}

// since lists a collection and those that took its place.
func (w *state) since(v *graph.Value) []*graph.Value {
	out := []*graph.Value{v}
	for i := 0; i < len(out); i++ {
		for _, x := range w.alike.became[out[i]] {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// replaces notes that a collection took the place of another.
func (w *state) replaces(old, now *graph.Value) {
	w.alike.became[old] = append(w.alike.became[old], now)
	if of := w.alike.sharing[old]; len(of) > 0 {
		w.alike.sharing[now] = slices.Clone(of)
	}
}

// maybeSame lists the objects that an object may be.
func (w *state) maybeSame(object *graph.Value) []*graph.Value {
	var out []*graph.Value
	for _, h := range w.alike.sharing[object] {
		for _, x := range slices.Concat(h.parts, w.handedOn(h)) {
			if x != nil && x != object && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}
