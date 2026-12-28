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
		before := q.relied
		q.relied = Assumptions{}
		value := answer()
		got, _ = in.LoadOrStore(key, remembered[T]{value, q.relied.Items()})
		q.relied = before
	}
	r := got.(remembered[T])
	q.relied.Add(r.relied...)
	return r.value
}

// passes lists the uses of a variable that give its value, or a part of it, to
// something else. Most uses only read it, so there are few.
func (t *touching) passes(b Binding) []passed {
	var got remembered[[]passed]
	home := t.passScope(b)
	if home.Valid() {
		got = remember(t.asker, &t.uses, passesOf(b), func() remembered[[]passed] { return t.passing(b, home)[b] })
	} else {
		got = remember(t.asker, &t.uses, spelled(b.Name), func() map[Binding]remembered[[]passed] { return t.passing(b, home) })[b]
	}
	t.relied.Add(got.relied...)
	return got.value
}

// A fresh declaration can identify a binding without enclosing its uses.
// Locate its lexical owner without changing the identity used for transfers.
func (t *touching) passScope(b Binding) syntax.Node {
	n := b.Scope
	if local(b) {
		return n
	}
	if len(t.runs) != 0 || !n.Valid() || n.Kind() != syntax.Binding || !n.Has(syntax.IsDeclares) || n.Tree().HasLoss() {
		return syntax.Node{}
	}
	target := n.One(syntax.PartTargets)
	if !target.Valid() || target.Kind() != syntax.Name || target.Name() != b.Name {
		return syntax.Node{}
	}
	f := t.fileOf(n)
	if f == nil || f.tree != n.Tree() {
		return syntax.Node{}
	}
	d := f.saidAt(target)
	if d == nil || d.from != n || d.binding(f.rules) != b || !local(Binding{Scope: d.home}) || !inScope(n, d.home) {
		return syntax.Node{}
	}
	return d.home
}

// passing reads every use that can be of a variable. What resolving and
// following the uses of one variable assumes is kept apart from the others with
// its name.
func (t *touching) passing(b Binding, home syntax.Node) map[Binding]remembered[[]passed] {
	out := map[Binding]remembered[[]passed]{}
	index := t.words()
	refs := index.that(b)
	declared := home.Valid() && home != b.Scope
	if declared {
		refs = index.inTree(b.Name, home.Tree())
	}
	for _, o := range refs {
		n := index.node(o)
		if declared && !inScope(n, home) {
			continue
		}
		if up := n.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
			n = up
		}
		if !t.passedBy(n, nil) {
			continue
		}
		before := t.relied
		t.relied = Assumptions{}
		of := t.bound(n)
		// Only unscoped lookups share results with other bindings.
		if of == (Binding{}) || len(t.runs) == 0 && of != b && (home.Valid() || of.Name != b.Name || t.passScope(of).Valid()) {
			t.relied = before
			continue
		}
		uses := out[of]
		t.relied = Assumptions{list: also(uses.relied, t.relied.Items())}
		var p passed
		if t.passedBy(n, &p) {
			uses.value = append(uses.value, p)
		}
		uses.relied, t.relied = t.relied.Items(), before
		if len(uses.value)+len(uses.relied) > 0 {
			out[of] = uses
		}
	}
	return out
}

// With no output, passedBy asks only whether any target can receive this
// value. Calls may pass it on. A use without a destination needs no lookup
// or assumptions about which variable it names.
func (t *touching) passedBy(n syntax.Node, out *passed) bool {
	var whole, parts *[]taker
	if out != nil {
		whole, parts = &out.whole, &out.parts
	}
	found := t.takes(n, whole)
	if by, depth := target(n); depth == 0 && by.Valid() && by.Kind() == syntax.Binding {
		found = t.takes(by, whole) || found // a = b = [] gives a what it gives b
	}
	for up := n.Parent(); up.One(syntax.PartObject) == n; n, up = up, up.Parent() {
		found = t.takes(up, parts) || found
	}
	return found
}
