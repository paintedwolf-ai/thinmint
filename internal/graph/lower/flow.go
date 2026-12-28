package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A path is one way through the test up to a point. Paths share the events they
// have in common.
type path struct {
	last      *event
	known     *choice
	defers    *deferred
	seen      int      // stands for the checks and exits so far, in order
	pending   *waiting // the exits that wait while cleanup runs
	unknown   bool     // the path may not be possible from some point on
	doubted   bool     // later checks depend on an uncertain transfer
	failed    int      // the innermost arm in which a failure was recorded that lets the test go on
	swallowed bool     // a handler took a failed check
	handled   bool     // a handler took a failure
	mayCatch  bool     // it also stands for paths on which a handler took the failure of a call
	visited   bool     // the path passed through a loop
	turned    *turn
}

// turn is a condition that sent a path its way. Unlike a choice it stays when
// nothing holds the value any more.
type turn struct {
	of     *graph.Value
	truth  bool
	before *turn
}

// anyTurn marks a choice without a single known guard.
var anyTurn = &turn{}

func (t *turn) same(o *turn) bool {
	for t != o {
		if t == nil || o == nil || t.of != o.of || t.truth != o.truth {
			return false
		}
		t, o = t.before, o.before
	}
	return true
}

func (t *turn) or(o *turn) *turn {
	if t.same(o) {
		return t
	}
	return anyTurn
}

// without forgets a condition that turned out to be what a check states.
func (t *turn) without(guard *graph.Value) *turn {
	switch {
	case t == nil || t == anyTurn:
		return t
	case t.of == guard:
		return t.before
	}
	return &turn{t.of, t.truth, t.before.without(guard)}
}

// turnedBefore returns what makes every path forget the conditions that it takes
// from now on. The parts of a condition are no conditions of their own.
func (f *flow) turnedBefore() func() {
	if !f.live() || slices.ContainsFunc(f.paths, func(p path) bool { return !p.turned.same(f.paths[0].turned) }) {
		return func() {}
	}
	was := f.paths[0].turned
	return func() {
		for i := range f.paths {
			f.paths[i].turned = was
		}
	}
}

// event is something that happened on a path: a *graph.Check, *graph.Operation,
// *graph.Region, *graph.Visit, *graph.Exit, a caught exit, a graph.Span, or
// what happened on either of two paths.
type event struct {
	before *event
	depth  int
	what   any
}

type either [2]*event

func (e *event) then(what any) *event {
	if e == nil {
		return &event{what: what, depth: 1}
	}
	return &event{e, e.depth + 1, what}
}

// or is the history of two paths that became one, after what they share.
func (e *event) or(o *event) *event {
	if e == o {
		return e
	}
	a, b := e, o
	for a != b {
		if b == nil || a != nil && a.depth >= b.depth {
			a = a.before
		} else {
			b = b.before
		}
	}
	return a.then(either{e, o})
}

// caught marks an earlier exit of the path as stopped by a handler, or replaced
// by an exit of the cleanup it ran.
type caught struct {
	contained  bool // a rejection or failed attempt, not a catch in the caller
	exit       *graph.Exit
	goesOn     *graph.Region // where control resumes after catching it
	handler    *graph.Region // the handler region that caught it, if any
	expectedBy *graph.Check  // the expectation that accepted it, if any
}

// doubted marks a check reached only through an uncertain transfer on this path.
type doubted struct{ check *graph.Check }

// choice is what holds on one path only: the truth of a condition, or which
// value a joined value is.
type choice struct {
	before *choice
	number int // the same for equal lists of choices
	depth  int
	of, is *graph.Value
	truth  bool
}

// more puts a choice after the others.
func (m *memory) more(c *choice, of, is *graph.Value, truth bool) *choice {
	out := &choice{before: c, of: of, is: is, truth: truth}
	out.number = m.choices.of(c.id(), out)
	if c != nil {
		out.depth = c.depth + 1
	}
	return out
}

// common is the end that two lists of choices share.
func (c *choice) common(o *choice) *choice {
	for c != o {
		if o == nil || c != nil && c.depth >= o.depth {
			c = c.before
		} else {
			o = o.before
		}
	}
	return c
}

func (c *choice) id() int {
	if c == nil {
		return 0
	}
	return c.number
}

// numbers gives equal lists of choices the same number. A list is known by the
// number of the rest of it and by one more choice.
type numbers map[listed]int

type listed struct {
	rest   int
	of, is *graph.Value
	truth  bool
}

func (n numbers) of(rest int, c *choice) int {
	key := listed{rest, c.of, c.is, c.truth}
	id, ok := n[key]
	if !ok {
		id = len(n) + 1
		n[key] = id
	}
	return id
}

// flow is every path that is at one point, with the values they share. Without
// a path the point is not reached, and the code there is still read.
type flow struct {
	paths []path
	env   *env
}

func (f flow) live() bool { return len(f.paths) > 0 }

// history numbers sequences of events, so that two paths have the same number
// exactly if they saw the same events.
type history struct {
	next map[[2]int]int
	ids  map[any]int
	made []sequel     // by number, from 1, once index has run
	bare map[int]bare // by number
	took bool         // a handler took the failure of a call
}

// sequel is the event that made one sequence of another, or the number of
// another sequence that it became one with.
type sequel struct {
	of   int
	what any
}

func newHistory() *history {
	return &history{next: map[[2]int]int{}, ids: map[any]int{}, bare: map[int]bare{}}
}

func (h *history) after(seen int, what any) int {
	id, ok := h.ids[what]
	if !ok {
		id = len(h.ids) + 1
		h.ids[what] = id
		if c, ok := what.(caught); ok && c.exit.Implicit {
			h.took = true
		}
	}
	key := [2]int{seen, id}
	n, ok := h.next[key]
	if !ok {
		n = len(h.next) + 1
		h.next[key] = n
		if h.made != nil {
			h.made = append(h.made, sequel{seen, what})
		}
	}
	return n
}

// index lists what made each sequence. Few tests need it, so it is made when one
// asks for it first.
func (h *history) index() {
	if h.made != nil {
		return
	}
	what := make([]any, len(h.ids)+1)
	for w, id := range h.ids {
		what[id] = w
	}
	h.made = make([]sequel, len(h.next))
	for key, n := range h.next {
		h.made[n-1] = sequel{key[0], what[key[1]]}
	}
}

// bare is a sequence without the failures of calls that a handler took. open has
// the failures that no handler has taken yet.
type bare struct {
	of   int
	open []*graph.Exit
}

// plain is the number of a sequence without the failures of calls that a handler
// took. A failure that none took stays, since it ends the test.
func (h *history) plain(seen int) int {
	b := h.without(seen)
	for _, e := range b.open {
		b.of = h.after(b.of, e)
	}
	return b.of
}

func (h *history) without(seen int) bare {
	var after []int
	var out bare
	for n := seen; n > 0; n = h.made[n-1].of {
		if known, ok := h.bare[n]; ok {
			out = known
			break
		}
		after = append(after, n)
	}
	for _, n := range slices.Backward(after) {
		switch what := h.made[n-1].what.(type) {
		case int:
			other := h.without(what)
			if other.of != out.of {
				out.of = h.after(min(out.of, other.of), max(out.of, other.of))
			}
			for _, e := range other.open {
				if !slices.Contains(out.open, e) {
					out.open = append(slices.Clone(out.open), e)
				}
			}
		case caught:
			if what.exit.Implicit {
				out.open = slices.DeleteFunc(slices.Clone(out.open), func(e *graph.Exit) bool { return e == what.exit })
			} else {
				out.of = h.after(out.of, what)
			}
		case *graph.Exit:
			if what.Implicit {
				out.open = append(slices.Clone(out.open), what)
			} else {
				out.of = h.after(out.of, what)
			}
		default:
			out.of = h.after(out.of, what)
		}
		h.bare[n] = out
	}
	return out
}

// record adds an event to every path of the current flow.
func (w *ways) record(what any) {
	w.cost.Work += len(w.now.paths)
	for i := range w.now.paths {
		w.recordOn(&w.now.paths[i], what)
	}
}

func (w *ways) recordOn(p *path, what any) {
	switch e := what.(type) {
	case *graph.Check:
		if p.doubted {
			p.last = p.last.then(doubted{e})
		}
	case caught:
		if e.exit.Certain {
			e.exit.MayBeCaught = true
		}
	}
	p.last = p.last.then(what)
	switch what.(type) {
	case *graph.Visit:
		p.visited = true
	case *graph.Check, *graph.Exit, caught, rejection, observed, unsettled:
		p.seen = w.history.after(p.seen, what)
		w.changed(nil)
	}
}

// on returns what a value is on this path.
func (p *path) on(v *graph.Value) *graph.Value {
	for v != nil && v.Kind == graph.JoinKind {
		c := p.choiceOf(v)
		if c == nil || c.is == nil {
			return v
		}
		v = c.is
	}
	return v
}

func (p *path) choiceOf(v *graph.Value) *choice {
	for c := p.known; c != nil; c = c.before {
		if c.of == v {
			return c
		}
	}
	return nil
}

// likeness is all that a fact or later code can tell paths apart by.
type likeness struct {
	seen, known        int
	defers             *deferred
	pending            *waiting
	unknown, doubted   bool
	failed             int
	swallowed, handled bool
}

func (m *memory) likeness(p path, known int) likeness {
	return likeness{p.seen, known, p.defers, p.pending, p.unknown, p.doubted, p.failed, p.swallowed, p.handled}
}

// One cleanup can join the same waiting paths after each deferred call.
// Its indexes and destination belong to that cleanup alone.
type merging struct {
	*ways
	paths   []path
	matches map[likeness]int
	groups  map[exitGroup]int
}

type exitGroup struct {
	defers *deferred
	leads  leading
}

// merge compacts its owned path slice in encounter order. Paths nothing
// can distinguish become one. Without room the rest become unknown.
func (w *merging) merge(f flow) flow {
	if len(f.paths) < 2 {
		return f
	}
	if w.matches == nil {
		w.matches = make(map[likeness]int, len(f.paths))
	} else {
		clear(w.matches)
	}
	at := w.matches
	out := f.paths[:0]
	known := map[*choice]*choice{}
	for _, p := range f.paths {
		p.known = w.relevant(f.env, p.known, known)
		k := w.likeness(p, p.known.id())
		if i, ok := at[k]; ok {
			out[i].last, out[i].turned, out[i].mayCatch, out[i].visited = out[i].last.or(p.last), out[i].turned.or(p.turned), out[i].mayCatch || p.mayCatch, out[i].visited || p.visited
			continue
		}
		at[k] = len(out)
		out = append(out, p)
	}
	for n := 0; n != len(out); {
		n = len(out)
		out = w.settle(out)
	}
	out = w.mergeOpaque(out)
	if len(out) > maxPaths && w.history.took {
		out = w.withoutFailures(out)
	}
	w.most = max(w.most, len(out))
	if len(out) > maxPaths {
		w.full = true
		if w.tell(unknown{reason: "path limit", at: w.statement, extent: graph.VariableExtent}) {
			w.atLimit("path limit")
		}
	}
	if w.full {
		out = w.collapse(out)
	}
	clear(f.paths[len(out):])
	return flow{out, f.env}
}

// withoutFailures lets a path on which no call failed also stand for those that
// differ from it only in failures of calls that a handler took. It is only asked
// where the paths are too many, since it forgets which calls these were.
func (w *merging) withoutFailures(paths []path) []path {
	base := func(p path) likeness {
		k := w.likeness(p, p.known.id())
		k.seen, k.handled = w.history.plain(p.seen), false
		return k
	}
	w.history.index()
	at := map[likeness]int{}
	for i, p := range paths {
		if p.seen == w.history.plain(p.seen) && !p.mayCatch {
			at[base(p)] = i
		}
	}
	find := func(p path) (int, bool) {
		k := base(p)
		if of, ok := at[k]; ok {
			return of, true
		}
		// A non-unknown path whose doubt came from caught implicit failures can
		// also merge into an undoubted plain path with the same plain history.
		if !p.unknown && (p.seen != k.seen || p.mayCatch) && k.doubted {
			k.doubted = false
			of, ok := at[k]
			return of, ok
		}
		return 0, false
	}
	stands := map[int]*path{}
	out := make([]path, 0, len(paths)) // the ones that stand for others do not move
	for i, p := range paths {
		if of, ok := find(p); !ok || of == i {
			out = append(out, p)
			if ok {
				stands[of] = &out[len(out)-1]
			}
		}
	}
	for i, p := range paths {
		if of, ok := find(p); ok && of != i {
			o := stands[of]
			o.last, o.turned, o.mayCatch, o.visited = o.last.or(p.last), o.turned.or(p.turned), true, o.visited || p.visited
		}
	}
	return out
}

// mergeOpaque folds together uncertain paths that agree on recorded checks,
// known guards, exits and failure state while leaving concrete paths untouched.
func (w *merging) mergeOpaque(paths []path) []path {
	opaque := 0
	for _, p := range paths {
		if (p.unknown || p.doubted) && p.defers == nil {
			opaque++
		}
	}
	if opaque < 2 {
		return paths
	}
	if w.history.took {
		w.history.index()
	}
	at := map[likeness]int{}
	out := paths[:0]
	for _, p := range paths {
		if (!p.unknown && !p.doubted) || p.defers != nil {
			out = append(out, p)
			continue
		}
		seen := p.seen
		if w.history.took && p.handled {
			seen = w.history.plain(seen)
		}
		k := w.likeness(p, p.known.id())
		k.seen = seen
		if i, ok := at[k]; ok {
			o := &out[i]
			if o.seen != p.seen {
				o.seen = seen
				o.mayCatch = true
			}
			o.last = o.last.or(p.last)
			o.turned = o.turned.or(p.turned)
			o.mayCatch = o.mayCatch || p.mayCatch
			o.visited = o.visited || p.visited
			continue
		}
		at[k] = len(out)
		out = append(out, p)
	}
	return out
}

// collapse makes one path of all that can go on together. It holds what they
// all did, and is unknown because each of them did more.
func (w *merging) collapse(paths []path) []path {
	if w.groups == nil {
		w.groups = make(map[exitGroup]int, len(paths))
	} else {
		clear(w.groups)
	}
	at := w.groups
	out := paths[:0]
	for _, p := range paths {
		k := exitGroup{p.defers, p.pending.leads()}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, p)
			continue
		}
		o := &out[i]
		if o.seen != p.seen {
			o.unknown, o.doubted = true, true
			o.seen = w.history.after(min(o.seen, p.seen), max(o.seen, p.seen))
		}
		o.last, o.known, o.mayCatch, o.visited = o.last.or(p.last), w.shared(o.known, p.known), o.mayCatch || p.mayCatch, o.visited || p.visited
		o.unknown, o.doubted, o.failed = o.unknown || p.unknown, o.doubted || p.doubted, min(o.failed, p.failed)
		o.turned = o.turned.or(p.turned)
		o.swallowed, o.handled = o.swallowed && p.swallowed, o.handled || p.handled
	}
	return out
}

// shared keeps the choices that two paths have in common.
func (m *memory) shared(a, b *choice) *choice {
	type kind struct {
		of, is *graph.Value
		truth  bool
	}
	if a == nil || b == nil {
		return nil
	}
	end := a.common(b)
	if end == a {
		return a
	}
	// A choice above the shared tail can repeat one in the tail.
	on := map[kind]bool{}
	for c := b; c != nil; c = c.before {
		on[kind{c.of, c.is, c.truth}] = true
	}
	var kept []*choice
	c := a
	for ; c != end; c = c.before {
		if on[kind{c.of, c.is, c.truth}] {
			kept = append(kept, c)
		}
	}
	for _, k := range slices.Backward(kept) {
		c = m.more(c, k.of, k.is, k.truth)
	}
	return c
}

// settle makes one path of two that differ only in the truth of one condition.
// Together they say nothing about it.
func (w *merging) settle(paths []path) []path {
	// apart is a path with one condition left open: the choices before it and
	// those after it.
	type apart struct {
		like  likeness
		of    *graph.Value
		after int
	}
	if len(paths) < 2 {
		return paths
	}
	end := paths[0].known // no two paths differ from there on
	same := true
	for _, p := range paths[1:] {
		same = same && p.known == end
		end = end.common(p.known)
	}
	if same {
		return paths
	}
	// slotRef pins each omission key to the exact known-choice state of the
	// output slot that registered it. Once that slot settles a guard, its
	// known.id() changes so stale keys for other guards are skipped in O(1)
	// until the next pass of merge's fixed-point loop (which performs at most
	// len(paths)-1 shrinking passes plus one final pass).
	type slotRef struct {
		index int
		known int
	}
	at := map[apart]slotRef{}
	after := numbers{}
	out := paths[:0]
	var keys []apart
next:
	for j, p := range paths {
		keys = keys[:0]
		rest, pending := 0, p.known
		for c := p.known; c != end; c = c.before {
			w.cost.Work++
			if c.is == nil && !c.join() {
				// Only guards need a key. Include all intervening choices in order.
				for pending != c {
					rest = after.of(rest, pending)
					pending = pending.before
				}
				k := apart{w.likeness(p, c.before.id()), c.of, rest}
				if ref, ok := at[k]; ok && out[ref.index].known.id() == ref.known {
					if o := out[ref.index].choiceOf(c.of); o != nil && o.truth != c.truth {
						out[ref.index].known = w.without(out[ref.index].known, o)
						out[ref.index].last, out[ref.index].turned, out[ref.index].mayCatch, out[ref.index].visited = out[ref.index].last.or(p.last), out[ref.index].turned.or(p.turned), out[ref.index].mayCatch || p.mayCatch, out[ref.index].visited || p.visited
						continue next
					}
				}
				if j+1 < len(paths) {
					keys = append(keys, k)
				}
			}
		}
		ref := slotRef{index: len(out), known: p.known.id()}
		for _, k := range keys {
			at[k] = ref
		}
		out = append(out, p)
	}
	return out
}

func (c *choice) join() bool { return c.of != nil && c.of.Kind == graph.JoinKind }

func (m *memory) without(c, drop *choice) *choice {
	if c == drop {
		return c.before
	}
	return m.more(m.without(c.before, drop), c.of, c.is, c.truth)
}

// relevant drops the choices about values that nothing holds any more. Paths
// share the ends of their lists, and done has what came of each.
func (m *memory) relevant(e *env, c *choice, done map[*choice]*choice) *choice {
	var above []*choice
	x := c
	for ; x != nil; x = x.before {
		if _, ok := done[x]; ok {
			break
		}
		above = append(above, x)
	}
	out := done[x]
	for _, x := range slices.Backward(above) {
		switch {
		case m.directHolder(e, x.of).slot == nil:
		case out == x.before:
			out = x
		default:
			out = m.more(out, x.of, x.is, x.truth)
		}
		done[x] = out
	}
	return out
}

// join brings flows back together. A binding that differs becomes a joined
// value, and each path remembers which one it has.
func (w *ways) join(base *env, flows ...flow) flow {
	return (&merging{ways: w}).join(base, flows...)
}

// The joined paths belong to the caller until its next join on this merger.
func (w *merging) join(base *env, flows ...flow) flow {
	live := slices.DeleteFunc(slices.Clone(flows), func(f flow) bool { return !f.live() })
	switch len(live) {
	case 0:
		if len(flows) == 0 {
			return flow{env: base}
		}
		return flow{env: flows[0].env}
	case 1:
		f := live[0]
		if len(f.paths) > 1 {
			w.paths = append(w.paths[:0], f.paths...)
			f.paths = w.paths
		}
		return w.merge(f)
	}
	if w.overBudget() {
		return flow{env: base}
	}
	out := flow{paths: w.paths[:0], env: base.push()}
	first := make([]int, len(live)) // where the paths of each flow start
	for i, f := range live {
		first[i] = len(out.paths)
		out.paths = append(out.paths, f.paths...)
	}
	values := make([]*graph.Value, len(live))
	apart := len(out.paths) <= maxPaths // otherwise the paths become one, which knows no choice
	envs := make([]*env, len(live))
	for i, f := range live {
		envs[i] = f.env
	}
	for _, s := range changedSlots(base, live) {
		if w.overBudget() {
			return flow{env: base}
		}
		if s.ofLoss {
			w.joinLoss(out.env, s, envs...)
			continue
		}
		one, set, same := (*graph.Value)(nil), false, true
		for i, f := range live {
			if values[i] = f.env.get(s); f.env.unset(s) {
				continue
			}
			if !set {
				one, set = values[i], true
			}
			same = same && values[i] == one
		}
		if same {
			if one != base.get(s) || s.losses != nil {
				w.put(out.env, s, one)
			}
			continue
		}
		if v := w.widest(values...); v != nil {
			w.put(out.env, s, v)
			continue
		}
		v, shared := w.joinStorage(base, out.env, envs, values)
		if g := w.views[v]; g == nil || s != &g.base {
			w.put(out.env, s, v)
		}
		if shared || !apart {
			continue
		}
		for i, is := range values {
			end := len(out.paths)
			if i+1 < len(live) {
				end = first[i+1]
			}
			for j := first[i]; j < end; j++ {
				p := &out.paths[j]
				p.known = w.more(p.known, v, is, false)
			}
		}
	}
	w.paths = out.paths
	return w.merge(out)
}

func (w *ways) joined(values []*graph.Value) *graph.Value {
	v := &graph.Value{Kind: graph.JoinKind, Unknown: true}
	for _, x := range values {
		if x == nil {
			continue
		}
		if len(v.Deps) == 0 {
			v.Span, v.Raw, v.Type = x.Span, x.Raw, x.Type
		}
		if x.Type != v.Type {
			v.Type = ""
		}
		if !slices.Contains(v.Deps, x) {
			v.Deps = append(v.Deps, x)
		}
	}
	return w.keep(v)
}

// split sends each path to the side that a condition has on it. A path on which
// it is not known goes to both.
func (w *state) split(guard *graph.Value) (yes, no flow) {
	yes.env, no.env = w.now.env.push(), w.now.env.push()
	if w.dependsOnEnd(guard) {
		defer func() { yes, no = yes.doubtful(), no.doubtful() }()
	}
	if guard == nil {
		yes.paths, no.paths = slices.Clone(w.now.paths), slices.Clone(w.now.paths)
		return yes, no
	}
	for _, p := range w.now.paths {
		is, known := w.truth(&p, guard)
		if !known {
			a, b := p, p
			a.known = w.more(a.known, guard, nil, true)
			b.known = w.more(b.known, guard, nil, false)
			a.turned, b.turned = &turn{guard, true, p.turned}, &turn{guard, false, p.turned}
			yes.paths, no.paths = append(yes.paths, a), append(no.paths, b)
			continue
		}
		if composed(guard) {
			p.turned = &turn{guard, is, p.turned} // its parts have decided it
		}
		if is {
			yes.paths = append(yes.paths, p)
		} else {
			no.paths = append(no.paths, p)
		}
	}
	if of, held := w.verdict(guard); of != nil {
		failed := &no
		if !held {
			failed = &yes
		}
		w.failedOn(failed, of)
	}
	return yes, no
}

// failedOn notes on each path of a flow the check that ran and failed when the
// test went on. For a compound conjunction, a conjunct is attributed only when
// every earlier conjunct is known to have held on that path and this conjunct
// either is known false or is the last conjunct. If a path lost conjunct-truth
// knowledge (for instance under path collapse) and gets no attributed conjunct,
// a failure exit without a fabricated conjunct identity is still recorded so
// the failing branch is never modeled as passing. One exit instance is shared
// across paths and across repeated checks of the same verdict so later history
// joins preserve it and repeated uses do not duplicate failures.
func (w *state) failedOn(f *flow, of *verdictOf) {
	checks := of.checks
	if !f.live() || len(checks) == 0 {
		return
	}
	cloned := false
	attributed := make([]bool, len(f.paths))
	seenByCheck := make([]map[*event]verdict, len(checks))
	for idx := range checks {
		c := checks[idx]
		if c.check.Fatal {
			continue
		}
		seen := map[*event]verdict{}
		seenByCheck[idx] = seen
		var ex *graph.Exit
		for i := range f.paths {
			p := &f.paths[i]
			if !w.precedingHeld(p, checks[:idx]) {
				continue
			}
			if c.condition != nil {
				is, known := w.truth(p, c.condition)
				if known && is {
					continue
				}
				if len(checks) > 1 && idx+1 < len(checks) && !(known && !is) {
					continue
				}
			} else if len(checks) > 1 && idx+1 < len(checks) {
				continue
			}
			if c.failed != nil && w.has(p.last, c.failed, seen) == yes {
				attributed[i] = true
				continue
			}
			if w.overBudget() {
				*f = f.uncertainContinuation()
				return
			}
			if !cloned {
				f.paths = slices.Clone(f.paths)
				p = &f.paths[i]
				cloned = true
			}
			if ex == nil {
				if c.failed != nil {
					ex = c.failed
				} else {
					ex = &graph.Exit{Kind: byFailure, Region: w.region, Span: c.check.Span, Check: c.check, Unconditional: !w.conditional}
				}
			}
			w.cost.Work++
			w.recordOn(p, ex)
			p.failed = w.level
			attributed[i] = true
		}
		if ex != nil && checks[idx].failed == nil {
			checks[idx].failed = ex
		}
	}
	fallbackSeen := map[*event]verdict{}
	for i := range f.paths {
		if attributed[i] {
			continue
		}
		p := &f.paths[i]
		if of.fallback != nil && w.has(p.last, of.fallback, fallbackSeen) == yes {
			continue
		}
		already := false
		for idx, c := range checks {
			if w.overBudget() {
				break
			}
			if c.check.Fatal {
				already = true
				break
			}
			if c.failed != nil && w.has(p.last, c.failed, seenByCheck[idx]) == yes {
				already = true
				break
			}
		}
		if w.overBudget() {
			*f = f.uncertainContinuation()
			return
		}
		if already {
			continue
		}
		if !cloned {
			f.paths = slices.Clone(f.paths)
			p = &f.paths[i]
			cloned = true
		}
		if of.fallback == nil {
			span := of.at
			if span == (graph.Span{}) {
				span = checks[0].check.Span
			}
			of.fallback = &graph.Exit{Kind: byFailure, Region: w.region, Span: span, Check: nil, Unconditional: !w.conditional}
		}
		w.cost.Work++
		w.recordOn(p, of.fallback)
		p.failed = w.level
	}
}

func (w *state) precedingHeld(p *path, prev []verdictCheck) bool {
	for _, c := range prev {
		if c.condition == nil {
			return false
		}
		if is, known := w.truth(p, c.condition); !known || !is {
			return false
		}
	}
	return true
}

// fork starts a region whose end joins several flows, and returns the values
// that all of them start from.
func (w *ways) fork() *env {
	base := w.now.env
	w.now.env = base.push()
	return base
}

// sometimes runs code that not every path of the region reaches.
func (w *ways) sometimes(run func()) {
	before := w.conditional
	w.conditional = true
	run()
	w.conditional = before
}
