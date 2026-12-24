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
func (w *knowledge) itemKey(form, value string) string {
	if form == "text" && w.rules.MemberKeys == language.Yes {
		return value
	}
	return "[" + form + " " + value + "]"
}

// parts lists what a literal collection holds, and whether the source writes the
// keys.
func (w *knowledge) parts(v *graph.Value) (out []part, keyed bool) {
	at, placed := 0, true
	for _, a := range v.Args {
		p := part{value: a}
		switch {
		case a.Kind == spreadKind:
			placed = false
		case a.Kind == pairKind:
			keyed = true
			p.value = a.Args[len(a.Args)-1]
			if len(a.Args) == 1 {
				p.key, p.known = a.Name, true
				break
			}
			l := w.about[a.Args[0]].literal
			if p.known = l != nil && l.Complete; !p.known {
				placed = false
				break
			}
			p.key = w.itemKey(l.Form, l.Value)
			if n, err := strconv.Atoi(l.Value); err == nil && l.Form == "number" {
				at, placed = n+1, true
			}
		case placed:
			p.key, p.known = w.itemKey("number", strconv.Itoa(at)), true
			at++
		}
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
		for _, of := range v.IterSources {
			l, m := w.of(of)
			least = max(least, l)
			if m >= 0 {
				most = m
			}
		}
		return least, most
	case v.IterKind != graph.IteratorNone && v.IterKind != graph.IteratorUnknown:
		return w.shortest(v.IterSources)
	case v.Text != nil && *v.Text == "":
		return 0, 0
	case v.Text != nil:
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
			l := w.about[p.value].literal
			if p.known = l != nil && l.Complete; p.known {
				p.key = w.itemKey(l.Form, l.Value)
			}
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

// unnamed resolves a named type declaration to its underlying type node,
// returning an invalid node if a cycle is encountered.
func (w *state) unnamed(t syntax.Node) syntax.Node {
	seen := map[syntax.Node]bool{}
	for t.Valid() && t.Kind() == syntax.Type && (t.Attr(syntax.AttrForm) == "named" || t.Attr(syntax.AttrForm) == "") && t.One(syntax.PartName).Valid() {
		if seen[t] {
			return syntax.Node{}
		}
		seen[t] = true
		id := w.Identity(t.One(syntax.PartName))
		if id.Outcome != resolve.Definite || !id.Decl.Valid() || id.Decl.Kind() != syntax.Type || !id.Decl.One(syntax.PartType).Valid() {
			return t
		}
		t = id.Decl.One(syntax.PartType)
	}
	return t
}

// lengthOf is the number of elements that the type of an array states. Without
// one the literal says it.
func (w *state) lengthOf(t syntax.Node) *extents {
	t = w.unnamed(t)
	if !t.Valid() || t.Attr(syntax.AttrForm) != "array" {
		return nil
	}
	args := t.All(syntax.PartArguments)
	if len(args) < 2 {
		return nil
	}
	if c, ok := w.Constant(args[1]); ok && c.Literal.Complete && c.Literal.Form == "number" {
		if n, err := strconv.ParseInt(c.Literal.Value, 0, 32); err == nil && n >= 0 {
			return &extents{int(n), int(n)}
		}
	}
	return &extents{0, -1}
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

// A bound method or escaped closure can change a collection without a
// visible write. Keep the literal only across simple local aliases.
func (w *walker) freshBinding(n syntax.Node, v, previous *graph.Value) *graph.Value {
	if !sequenceLiteral(v) || n.Kind() != syntax.Binding || w.frame.shared || w.stored[v] || n.Attr(syntax.AttrOp) != "" {
		return nil
	}
	to, from := n.All(syntax.PartTargets), n.All(syntax.PartValues)
	if len(to) != 1 || to[0].Kind() != syntax.Name || len(from) != 1 {
		return nil
	}
	if from[0].Kind() == syntax.Collection && w.span(from[0]) == v.Span || from[0].Kind() == syntax.Name && v == previous {
		return v
	}
	return nil
}

// freshSize requires that no expression can run between binding and read.
// Only the first guard of a branch has no preceding conditions.
func (t truths) freshSize(v *graph.Value) bool {
	at := t.about[v].from
	if !at.Valid() || at.Kind() != syntax.Call {
		return false
	}
	args := at.All(syntax.PartArguments)
	if len(args) != 1 || args[0].Attr(syntax.AttrSpread) != "" {
		return false
	}
	arg := args[0].One(syntax.PartValue)
	if !arg.Valid() {
		return false
	}
	if arg.Kind() == syntax.Collection && t.span(arg) == v.SizeOf.Span {
		return true
	}
	callee := at.One(syntax.PartCallee)
	if t.fresh != v.SizeOf || arg.Kind() != syntax.Name || !callee.Valid() || callee.Kind() != syntax.Name {
		return false
	}
	if !t.statement.Valid() || t.statement.Kind() != syntax.Branch || t.statement.One(syntax.PartSubject).Valid() {
		return false
	}
	arm := t.statement.One(syntax.PartArms)
	if !arm.Valid() || arm.One(syntax.PartTest) != at.Parent() {
		return false
	}
	parts := at.Parent().All(syntax.PartOperands)
	return len(parts) == 2 && (parts[0] == at && parts[1].Kind() == syntax.Literal || parts[1] == at && parts[0].Kind() == syntax.Literal)
}

// items are the elements of a value in order, if it is known what they are.
func (w *knowledge) items(v *graph.Value) []*graph.Value {
	for v != nil && w.about[v].stands != nil {
		v = w.about[v].stands
	}
	if v == nil || v.Kind != collectionKind {
		return nil
	}
	if least, most := w.size(v); least != most || most != len(v.Args) {
		return nil
	}
	if v.Name == "list" && len(v.Args) > 1 && slices.ContainsFunc(v.Args, func(a *graph.Value) bool { return a.Kind == pairKind }) {
		return nil // they need not stand in order
	}
	return v.Args
}

// copied says that code which is given a value gets one of its own.
func (w *knowledge) copied(v *graph.Value) bool {
	kind := language.Collection
	if w.about[v].record {
		kind = language.Record
	}
	return v.Kind == collectionKind && slices.Contains(w.rules.ValueCopies, kind)
}

// isRecord says that a literal makes a structure, or an array of a fixed length,
// whose parts are a part of it.
func (w *state) isRecord(n syntax.Node) bool {
	if n.Attr(syntax.AttrForm) == "record" {
		return true
	}
	t := w.unnamed(n.One(syntax.PartType))
	if !t.Valid() {
		return false
	}
	if t.Attr(syntax.AttrForm) == "array" {
		return true
	}
	if n.Attr(syntax.AttrForm) != "" || !t.One(syntax.PartName).Valid() {
		return false
	}
	id := w.Identity(t.One(syntax.PartName))
	return id.Decl.Valid() && id.Decl.Kind() == syntax.Class && id.Decl.Attr(syntax.AttrForm) == "class"
}

// madeOf is the class that a literal states, if it is in the tree.
func (w *knowledge) madeOf(n syntax.Node) *resolve.Identity {
	t := n.One(syntax.PartType)
	if !t.Valid() || !t.One(syntax.PartName).Valid() {
		return nil
	}
	id := w.names.Identity(t.One(syntax.PartName))
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class {
		return nil
	}
	return &id
}

// renew gives every place that holds a literal collection another value. It
// returns that value, or the same one if there is nothing to replace.
func (w spread) renew(v, by *graph.Value, kept keptBy) *graph.Value {
	if goesOnce(v) {
		return w.stale(v, by, nothing, nil, nil)
	}
	if v.Kind != collectionKind && w.about[v].sized == nil {
		if kept != elements {
			w.forget(v)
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
	return w.wentThroughSeen(v, map[*graph.Value]bool{})
}

func (w spread) wentThroughSeen(v *graph.Value, seen map[*graph.Value]bool) *graph.Value {
	if v == nil || !goesOnce(v) || seen[v] {
		return v
	}
	seen[v] = true
	for _, of := range v.IterSources {
		w.wentThroughSeen(of, seen)
	}
	return w.stale(v, v, nothing, nil, nil)
}

// usedUp notes that nothing is left of a value that can be gone through once.
func (w spread) usedUp(left *graph.Value) {
	if now := w.stale(left, left, nothing, nil, nil); now != left {
		known := w.about[now]
		known.sized = &extents{}
		w.about[now] = known
		now.Iterates(0, 0)
	}
}

// forget drops what the paths know of the truth of an object, if that depends on
// what is in it.
func (w spread) forget(v *graph.Value) {
	if !slices.Contains(w.rules.ValueFalsy, "empty_collection") && !slices.Contains(w.rules.OperatorUser, "truth") {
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
		if h.root == v {
			out = append(out, h.slot)
		} else if h.root.Kind == graph.JoinKind {
			w.lose(h.slot, by)
		}
	}
	return out
}

// isHeld says that something here leads to a literal.
func (w *ways) isHeld(v *graph.Value, seen map[*graph.Value]bool) bool {
	if seen[v] {
		return false
	}
	seen[v] = true
	return w.held(w.now.env, v) || slices.ContainsFunc(w.containers[v], func(c *graph.Value) bool { return w.isHeld(c, seen) })
}

// stale does the work of renew. An element that was inside became another.
func (w spread) stale(v, by *graph.Value, kept keptBy, inside, became *graph.Value) *graph.Value {
	if !w.isHeld(v, map[*graph.Value]bool{}) {
		return v
	}
	places, known := w.placed(v, by), w.about[v]
	out := w.keep(&graph.Value{Span: v.Span, Kind: "id", Raw: v.Raw, Type: v.Type, Unknown: true, ValueMutation: graph.ValueMutation{PossibleWriter: by.Origin}, Deps: []*graph.Value{by, v}})
	next := about{instance: known.instance, failure: known.failure, from: known.from, record: known.record}
	if kept == elements || known.record && known.sized != nil { // an array keeps its length
		least, most := w.size(v)
		next.sized = &extents{least, most}
		out.Iterates(least, most)
	} else {
		out.Iterates(0, -1)
	}
	w.about[out] = next
	if kept != nothing {
		w.carries(v, out, inside, became)
	}
	for _, s := range places {
		w.set(s, out)
	}
	for _, c := range w.containers[v] {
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
