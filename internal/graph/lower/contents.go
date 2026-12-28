package lower

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// A literal collection says what it holds. When code changes it, each place that
// holds it gets another value instead, so that nothing which reads a literal has
// to ask whether it still holds.

// extents bound a number of elements. most is -1 if there is no known limit.
type extents struct{ least, most int }

// keptBy says how much of a collection a change leaves as it was.
type keptBy int

const (
	nothing  keptBy = iota
	entries         // the ones that are not written, but not how many there are
	elements        // all of them, though one may have changed inside
)

// part is an element of a literal collection. Without a known key it can be any.
type part struct {
	key   string
	known bool
	value *graph.Value
}

// itemKey names the slot of an element. Where the elements of a map are its
// members, both ways to write one lead to the same slot.
func (w *knowledge) itemKey(l *syntax.LiteralValue) (string, bool) {
	if l == nil || !l.Complete {
		return "", false
	}
	key := l.AsKey(w.rules.MemberKeys)
	return w.slotKey(key.Form, key.Value), key.Complete
}

func (w *knowledge) slotKey(form, value string) string {
	if w.rules.MemberKeys == language.Yes {
		return value
	}
	return "[" + form + " " + value + "]"
}

// An ambiguous key may read a local value without proving that it does.
func (w *scope) uncertainKey(key syntax.Node) *graph.Value {
	v := w.made(key, "id")
	v.Unknown = true
	reach := []*graph.Value{v}
	for binding := range w.names.Identity(key).PossibleKeyReads(w.names.Identity) {
		if s := w.liveSlotOf(binding); s != nil {
			reach = append(reach, w.now.env.get(s))
		}
	}
	w.tell(unknown{reason: "a collection key can be a field or a value", at: key, extent: graph.VariableExtent, reach: reach})
	return v
}

// parts lists what a literal collection holds, and whether the source writes the
// keys.
func (w *knowledge) parts(v *graph.Value) (out []part, keyed bool) {
	var at resolve.Position
	for _, a := range v.Args {
		p := part{value: a}
		switch {
		case a.Kind == spreadKind:
			at = -1
		case a.Kind == pairKind:
			keyed, at = true, -1
			p.value = a.Args[len(a.Args)-1]
			if len(a.Args) == 1 {
				p.key, p.known = a.Name, true
				break
			}
			l := w.about[a.Args[0]].literal
			if p.key, p.known = w.itemKey(l); !p.known {
				break
			}
			at = resolve.IndexPosition(l)
		case at >= 0:
			p.key, p.known = w.slotKey("number", strconv.Itoa(int(at))), true
		}
		at = at.Next()
		out = append(out, p)
	}
	return out, keyed
}

// entryOf finds the element with a key in a literal collection. Of several with
// one key the last counts. A name as a key can be a constant if the source does
// not say that it names a field.
func (w *knowledge) entryOf(v *graph.Value, key string) *graph.Value {
	if v.Kind != collectionKind || v.Name == "set" {
		return nil
	}
	parts, keyed := w.parts(v)
	if keyed {
		slices.Reverse(parts)
	}
	for _, p := range parts {
		if !p.known || v.Name == "" && strings.HasPrefix(key, "[") != strings.HasPrefix(p.key, "[") {
			return nil
		}
		if p.key == key {
			return p.value
		}
	}
	return nil
}

// maxSizeWalk bounds recursive size and constant-integer resolution.
const maxSizeWalk = 64

// size bounds how many elements a value has.
func (w *knowledge) size(v *graph.Value) (least, most int) {
	s := sizes{knowledge: w, known: map[*graph.Value]extents{}}
	return s.of(v)
}

// sizes reads sizes that depend on each other, each of them once.
type sizes struct {
	*knowledge
	known map[*graph.Value]extents
	steps int
}

func (w *sizes) of(v *graph.Value) (least, most int) {
	if v == nil {
		return 0, -1
	}
	if s, ok := w.known[v]; ok {
		return s.least, s.most
	}
	if w.steps >= maxSizeWalk {
		return 0, -1
	}
	w.steps++
	w.known[v] = extents{0, -1} // mark before recursing so cycles return unknown
	l, m := w.read(v)
	w.known[v] = extents{l, m}
	return l, m
}

func (w *sizes) read(v *graph.Value) (least, most int) {
	if v == nil {
		return 0, -1
	}
	if x := w.about[v].stands; x != nil {
		return w.of(x)
	}
	if s := w.about[v].sized; s != nil {
		return s.least, s.most
	}
	if v.Origin != nil && v.Origin.Returned != nil {
		return w.of(v.Origin.Returned)
	}
	switch {
	case v.IterKind == graph.IteratorStrictZip:
		// It fails if the sizes differ, so what is known of one holds for all.
		most = -1
		for _, of := range v.IterSources() {
			l, m := w.of(of)
			least = max(least, l)
			if m >= 0 {
				most = m
			}
		}
		return least, most
	case v.IterKind != graph.IteratorNone && v.IterKind != graph.IteratorUnknown:
		return w.shortest(v.IterSources())
	}
	if text, decoded := v.DecodedText(); decoded {
		if text == "" {
			return 0, 0
		}
		return 1, -1
	}
	if v.Kind != collectionKind {
		return 0, -1
	}
	n := len(v.Args)
	if slices.ContainsFunc(v.Args, func(a *graph.Value) bool { return a.Kind == spreadKind }) {
		return min(1, n-1), -1
	}
	parts, keyed := w.parts(v)
	if !keyed && v.Name != "set" {
		return n, n
	}
	different, plain := map[string]bool{}, true
	for _, p := range parts {
		if v.Name == "set" {
			p.key, p.known = w.itemKey(w.about[p.value].literal)
		}
		plain = plain && p.known
		different[p.key] = true
	}
	switch {
	case n < 2 && v.Name == "set", keyed && n < 2 && v.Name == "map":
		return n, n
	case keyed && v.Name != "map" && v.Name != "record":
		return min(1, n), -1 // places that are left out count too
	case plain:
		return len(different), len(different)
	}
	return min(1, n), n
}

// counts notes that a value goes through n numbers.
func (w *knowledge) counts(v *graph.Value, n int) {
	known := w.about[v]
	known.sized = &extents{n, n}
	w.about[v] = known
	v.Iterates(n, n)
}

// whole is the number that a literal writes out, if it has no fraction.
func (w *knowledge) whole(v *graph.Value) (int, bool) {
	seen := map[*graph.Value]bool{}
	for v != nil && w.about[v].literal == nil {
		if seen[v] || len(seen) >= maxSizeWalk {
			return 0, false
		}
		seen[v] = true
		if x := w.about[v].stands; x != nil {
			v = x
			continue
		}
		if v.Origin != nil && v.Origin.Returned != nil {
			v = v.Origin.Returned
			continue
		}
		break
	}
	if v == nil {
		return 0, false
	}
	l := w.about[v].literal
	if l == nil || !l.Complete || l.Form != "number" {
		return 0, false
	}
	n, err := strconv.Atoi(l.Value)
	return n, err == nil
}

// between is how many whole numbers lie from a first one, or 0, up to an end that
// is not among them, in steps of a third, or 1. Overflows and non-positive steps
// are withheld as unknown.
func (w *knowledge) between(bounds []*graph.Value) (int, bool) {
	from, step := 0, 1
	var n []int
	for _, b := range bounds {
		x, ok := w.whole(b)
		if !ok {
			return 0, false
		}
		n = append(n, x)
	}
	switch len(n) {
	case 1:
		return max(0, n[0]), true
	case 3:
		step = n[2]
		fallthrough
	case 2:
		from = n[0]
	default:
		return 0, false
	}
	if step < 1 {
		return 0, false
	}
	end := n[1]
	if end <= from {
		return 0, true
	}
	span := uint64(end) - uint64(from)
	count := (span-1)/uint64(step) + 1
	if count > uint64(math.MaxInt) {
		return 0, false
	}
	return int(count), true
}

// shortest is the size of values that are gone through side by side.
func (w *sizes) shortest(values []*graph.Value) (least, most int) {
	most = -1
	for i, v := range values {
		l, m := w.of(v)
		if i == 0 || l < least {
			least = l
		}
		if m >= 0 && (most < 0 || m < most) {
			most = m
		}
	}
	return least, most
}

func sequenceLiteral(v *graph.Value) bool {
	return v != nil && v.Kind == collectionKind && (v.Name == "list" || v.Name == "tuple")
}

// indexed includes named sequences without presenting their source entries
// as a plain list to consumers that need every element written in order.
func (w *knowledge) indexed(v *graph.Value) bool {
	return v != nil && v.Kind == collectionKind && (v.Name == "list" || w.about[v].storage.indexed())
}

// items are the elements of a value in order, if it is known what they are.
func (w *knowledge) items(v *graph.Value) []*graph.Value {
	v = w.represented(v)
	if v == nil || v.Kind != collectionKind {
		return nil
	}
	if least, most := w.size(v); least != most || most != len(v.Args) {
		return nil
	}
	if w.indexed(v) && len(v.Args) > 1 && slices.ContainsFunc(v.Args, func(a *graph.Value) bool { return a.Kind == pairKind }) {
		return nil // they need not stand in order
	}
	return v.Args
}

// renew gives every place that holds a literal collection another value. It
// returns that value, or the same one if there is nothing to replace.
func (w *mutation) renew(v, by *graph.Value, kept keptBy) *graph.Value {
	if goesOnce(v) {
		return w.stale(v, by, nothing, nil, nil)
	}
	if v.Kind != collectionKind && w.about[v].sized == nil && !w.revisedLiteral(v) {
		if kept != elements {
			w.forget(v)
		}
		if len(w.views) != 0 && w.referenceCollection(v) != no {
			for _, parent := range w.parentsOf(v) {
				w.loseGroup(parent, by)
			}
		}
		return v
	}
	if v.Name == "tuple" && kept != elements {
		return v
	}
	return w.stale(v, by, kept, nil, nil)
}

// goesOnce says that a value is a known single-pass iterator (e.g. zip or
// enumerate): it is empty once code has iterated through all of it.
func goesOnce(v *graph.Value) bool {
	return v.IterKind != graph.IteratorNone && v.IterKind != graph.IteratorUnknown
}

// wentThrough notes that code goes through a value. How much of it is left after
// that is not known. It returns what is left.
func (w spread) wentThrough(v *graph.Value) *graph.Value {
	return w.mutation().wentThroughSeen(v)
}

func (w *mutation) wentThroughSeen(v *graph.Value) *graph.Value {
	if v == nil || !goesOnce(v) || w.seen[v] {
		return v
	}
	w.seen[v] = true
	for _, of := range v.IterSources() {
		w.wentThroughSeen(of)
	}
	return w.stale(v, v, nothing, nil, nil)
}

// usedUp notes that nothing is left of a value that can be gone through once.
func (w spread) usedUp(left *graph.Value) {
	if now := w.mutation().stale(left, left, nothing, nil, nil); now != left {
		known := w.about[now]
		known.sized = &extents{}
		w.about[now] = known
		now.Iterates(0, 0)
	}
}

func (w *knowledge) truthDependsOnContents() bool {
	return slices.Contains(w.rules.ValueFalsy, "empty_collection") || slices.Contains(w.rules.OperatorUser, "truth")
}

// forget drops what the paths know of the truth of an object, if that depends on
// what is in it.
func (w spread) forget(v *graph.Value) {
	if !w.removable[v] || !w.truthDependsOnContents() {
		return
	}
	for i := range w.now.paths {
		p := &w.now.paths[i]
		for c := p.choiceOf(v); c != nil && c.is == nil; c = p.choiceOf(v) {
			p.known = w.without(p.known, c)
		}
	}
}

// placed lists the slots that hold a value here. A slot that may hold it is lost.
func (w spread) placed(v, by *graph.Value) (out []*slot) {
	for _, h := range slices.Clone(w.holders[v]) {
		if w.now.env.kept(h.slot) != h.root || slices.Contains(out, h.slot) {
			continue
		}
		if h.root == v || w.about[h.root].stands == v {
			out = append(out, h.slot)
		} else if h.root.Kind == graph.JoinKind {
			w.lose(h.slot, by)
		}
	}
	return out
}

// reachableHolder follows immutable containment edges from each input to the
// newer literals built from it. A previous route still proves reachability
// while its slot holds the same root. Discovery can give a slot its first
// value without writing a cell. Reading a pending loss can write a cell
// without advancing time. Either change invalidates misses.
func (w *mutation) reachableHolder(v *graph.Value) holder {
	e := w.now.env
	if h := w.reached[v]; h.live(e) {
		return h
	}
	if w.root != e.root || w.when != w.ticks {
		w.root, w.when = e.root, w.ticks
		w.absent = nil
	}
	if w.absent[v] {
		return holder{}
	}
	if h := w.directHolder(e, v); h.slot != nil {
		return h
	}
	for _, outer := range w.parentsOf(v) {
		if h := w.reachableHolder(outer); h.slot != nil {
			if w.reached == nil {
				w.reached = make(map[*graph.Value]holder)
			}
			w.reached[v] = h
			return h
		}
	}
	if w.absent == nil {
		w.absent = make(map[*graph.Value]bool)
	}
	w.absent[v] = true
	return holder{}
}

func (w *mutation) parentsOf(v *graph.Value) []*graph.Value {
	parents := w.containers[v]
	w.cost.Work += len(parents)
	if w.overBudget() {
		return nil
	}
	return parents
}

// stale does the work of renew. An element that was inside became another.
func (w *mutation) stale(v, by *graph.Value, kept keptBy, inside, became *graph.Value) *graph.Value {
	if w.reachableHolder(v).slot == nil {
		return v
	}
	places, known := w.placed(v, by), w.about[v]
	out := w.keep(&graph.Value{Span: v.Span, Kind: "id", Raw: v.Raw, Type: v.Type, Unknown: true, ValueMutation: graph.ValueMutation{PossibleWriter: by.Origin}, Deps: []*graph.Value{by, v}})
	if kept == entries && w.namedRecord(v) {
		// The field slots below hold the current inputs, including other
		// members. A dependency on the old record would retain stale fields.
		out.Kind, out.Unknown, out.Deps = collectionKind, false, nil
	}
	next := about{instance: known.instance, failure: known.failure, from: known.from, storage: known.storage}
	if kept == elements || known.storage.recordLike() && known.sized != nil { // an array keeps its length
		least, most := w.size(v)
		next.sized = &extents{least, most}
		out.Iterates(least, most)
	} else {
		out.Iterates(0, -1)
	}
	w.about[out] = next
	if group := w.views[v]; group != nil {
		w.views[out], w.losses[out] = group, w.lossOf(v)
		if w.losses[v] != &group.lost {
			w.now.env.set(&group.base, out, w.tick())
		}
	}
	if kept != nothing {
		w.carries(v, out, inside, became)
	}
	for _, s := range places {
		w.set(s, out)
	}
	parents := w.parentsOf(v)
	for _, c := range parents {
		// A revised reference still reaches its enclosing storage.
		// Share the original edges without appending through either alias.
		if w.views[c] != nil && w.containers[out] == nil && w.referenceCollection(v) != no {
			w.containers[out] = slices.Clip(parents)
		}
		w.loseGroup(c, by)
		w.stale(c, by, elements, v, out)
	}
	return out
}

// carries gives a value the members and elements of another.
func (w spread) carries(from, to, inside, became *graph.Value) {
	put := func(member string, held *graph.Value) {
		if held == inside {
			held = became
		}
		if held != nil {
			w.set(w.memberSlot(to, member), held)
		}
	}
	if from.Kind == collectionKind {
		parts, _ := w.parts(from)
		for _, p := range parts {
			if p.known {
				put(p.key, w.entryOf(from, p.key))
			}
		}
	}
	for _, s := range slices.Clone(w.byObject[from]) {
		put(s.member, w.now.env.get(s))
	}
}
