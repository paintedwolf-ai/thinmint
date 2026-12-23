package resolve

import (
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// passed is what one use of a variable gives the value to.
type passed struct {
	whole []taker // the value itself
	parts []taker // something taken from it
}

// Keys of what is remembered about the uses of variables.
type (
	spelled  string  // the uses that pass a value on, by variable, of all with one name
	passesOf Binding // the same for one local variable
	heldIn   struct {
		of Binding
		at syntax.Node // the declaration that gives it the list
	}
)

// remembered is an answer about uses, with what finding it assumed.
type remembered[T any] struct {
	value  T
	relied []Assumption
}

// remember answers once for all queries of a program. An answer that is part of
// another question is found anew, because it can rely on what is still open.
func remember[T any](q *asker, in *sync.Map, key any, answer func() T) T {
	if len(q.runs) > 0 {
		return answer()
	}
	got, ok := in.Load(key)
	if !ok {
		before, beforeSeen := q.relied, q.reliedSeen
		q.relied, q.reliedSeen = nil, nil
		value := answer()
		got, _ = in.LoadOrStore(key, remembered[T]{value, q.relied})
		q.relied, q.reliedSeen = before, beforeSeen
	}
	r := got.(remembered[T])
	q.note(r.relied)
	return r.value
}

// passes lists the uses of a variable that give its value, or a part of it, to
// something else. Most uses only read it, so there are few.
func (t *touching) passes(b Binding) []passed {
	var got remembered[[]passed]
	if local(b) {
		got = remember(t.asker, &t.uses, passesOf(b), func() remembered[[]passed] { return t.passing(b)[b] })
	} else {
		got = remember(t.asker, &t.uses, spelled(b.Name), func() map[Binding]remembered[[]passed] { return t.passing(b) })[b]
	}
	t.note(got.relied)
	return got.value
}

// passing reads every use that can be of a variable. What resolving and
// following the uses of one variable assumes is kept apart from the others with
// its name.
func (t *touching) passing(b Binding) map[Binding]remembered[[]passed] {
	out := map[Binding]remembered[[]passed]{}
	for _, n := range t.words().that(b) {
		if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
			n = up
		}
		before, beforeSeen := t.relied, t.reliedSeen
		t.relied, t.reliedSeen = nil, nil
		of := t.bound(n)
		if of == (Binding{}) {
			t.relied, t.reliedSeen = before, beforeSeen
			continue
		}
		uses := out[of]
		t.relied, t.reliedSeen = also(uses.relied, t.relied), nil
		if p := t.passedBy(n); len(p.whole)+len(p.parts) > 0 {
			uses.value = append(uses.value, p)
		}
		uses.relied, t.relied, t.reliedSeen = t.relied, before, beforeSeen
		if len(uses.value)+len(uses.relied) > 0 {
			out[of] = uses
		}
	}
	return out
}

// passedBy is what one use gives the value to.
func (t *touching) passedBy(n syntax.Node) passed {
	p := passed{whole: t.takes(n)}
	if by, depth := target(n); depth == 0 && by.Valid() && by.Kind() == syntax.Binding {
		p.whole = append(p.whole, t.takes(by)...) // a = b = [] gives a what it gives b
	}
	for up := n.Parent(); up.One(syntax.PartObject) == n; n, up = up, up.Parent() {
		p.parts = append(p.parts, t.takes(up)...)
	}
	return p
}
