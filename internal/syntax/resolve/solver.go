package resolve

import (
	"math"
	"slices"
	"sync"
)

// solver answers one question and those it leads to. A question that leads back
// to itself is answered as far as it is known until then. It knows nothing of
// what is asked.
type solver struct {
	store  *sync.Map          // what is final, for every solver of a program
	asked  map[any]int        // the questions that are being answered, by how deep they are
	runs   []int              // the number of the attempt at each of them
	kept   map[any]answered   // answers that hold as long as a question around them is open
	guess  map[any][]Identity // what a question that led back to itself was taken to give
	tied   []any              // the questions whose answers rely on one that is still open
	tries  int
	missed bool // a guess was wrong

	steps, most int  // the questions behind the outermost one, now and at the most, each as often as it was asked
	depth       int  // how deep one of them stood
	spent       bool // there were too many

	low int // the outermost open question that the current answer relies on
}

// answered is an answer that relies on a question that is still open.
type answered struct {
	ids     []Identity
	at, try int // it holds during this attempt at the question of this depth, the outermost that it relies on
}

// final is an answer that relies on nothing open. It is remembered for every
// query. So that no answer depends on what was asked before, a remembered one
// counts as many questions as a new one, and is not used inside its own circle:
// a new one would be found another way there. One gap is left: of two questions
// of one circle that both come close to the limit, the one that is asked first
// can be answered and the other one be too much.
type final struct {
	ids          []Identity
	steps, depth int   // the most that finding it took
	circle       []any // the questions that led to it and to which it led
	wide         bool  // there are too many of those to list
}

const (
	deepest  = 2_000
	longest  = 20_000 // questions behind one answer, where one that relies on nothing open is one
	widest   = 2_000
	attempts = 12
	nobody   = math.MaxInt

	tooMuch  = "it depends on too many other names"
	itsOwn   = "it refers to itself"
	unstable = "what it depends on refers back to it"
)

func newSolver(store *sync.Map) *solver {
	return &solver{store: store, asked: map[any]int{}, kept: map[any]answered{}, guess: map[any][]Identity{}, low: nobody}
}

// rely notes that the current answer depends on the open question of a depth.
// None can be answered for good after it has relied on one below 0.
func (q *solver) rely(at int) { q.low = min(q.low, at) }

// closed reports whether nothing that is still open can change the answer.
func (q *solver) closed() bool { return q.low == nobody }

// answer takes a question that is open already to give first, and tries again
// with what came out until that is no news. So a value that several places give
// each other is unknown until one of them has it from elsewhere, and a name that
// modules pass on to each other is absent until one of them has it. A question
// that takes too many others is unknown, and those inside it are left to be
// asked on their own.
func (q *solver) answer(key any, first Identity, answer func() Identity) Identity {
	return q.joint(key, func() []Identity { return []Identity{first} }, func() []Identity { return []Identity{answer()} })[0]
}

// joint is answer for a question that has several answers at once. It may give
// a single one that stands for all.
func (q *solver) joint(key any, first, answer func() []Identity) []Identity {
	at := len(q.runs)
	if at > 0 && (q.spent || q.steps >= longest) {
		return q.exceeded()
	}
	if open, ok := q.asked[key]; ok {
		q.count()
		q.rely(open)
		return q.guessed(key, first)
	}
	if got, ok := q.store.Load(key); ok {
		if f := got.(final); at == 0 {
			return f.ids
		} else if !q.inside(f) {
			return q.reuse(f)
		}
	}
	if k, ok := q.kept[key]; ok && (k.at < 0 || k.at < at && q.runs[k.at] == k.try) {
		q.count()
		q.rely(k.at)
		return k.ids
	}
	if at == 0 {
		q.steps, q.most, q.depth, q.spent, q.tied = 0, 0, 0, false, nil
	}
	if at > deepest {
		return q.exceeded()
	}
	before, most, tied := q.steps, q.most, len(q.tied)
	low, missed, depth := q.low, q.missed, q.depth
	q.steps++
	q.most, q.depth = q.steps, at
	q.asked[key] = at
	q.runs = append(q.runs, 0)
	ids := q.attempt(key, at, answer)
	delete(q.asked, key)
	q.runs = q.runs[:at]
	f := final{ids: ids, steps: q.most - before, depth: q.depth - at}
	if q.spent && at == 0 {
		q.low, f.ids, f.steps = nobody, []Identity{unknown(tooMuch)}, longest+1
		ids = f.ids
	}
	if q.low >= at {
		f.circle, f.wide = q.untie(key, tied)
		if q.spent {
			f.circle, f.wide = nil, false // one that leads here takes too many as well
		}
		q.store.LoadOrStore(key, f)
		q.steps = before + 1
		q.low, q.missed = nobody, false
	} else {
		q.keep(key, ids)
	}
	q.most, q.depth = max(most, q.most), max(depth, q.depth)
	q.low, q.missed = min(low, q.low), missed || q.missed
	return ids
}

// count adds a question that was answered already.
func (q *solver) count() {
	q.steps++
	q.most = max(q.most, q.steps)
}

func (q *solver) guessed(key any, first func() []Identity) []Identity {
	if _, ok := q.guess[key]; !ok {
		q.guess[key] = first()
	}
	return q.guess[key]
}

// improve changes one part of what an open question is taken to give, for all
// that is asked from then on.
func (q *solver) improve(key any, part int, id Identity) {
	if q.guess[key][part].equal(id) {
		return
	}
	q.guess[key][part] = id
	q.missed = true
	q.tries++
	q.runs[q.asked[key]] = q.tries
}

// attempt answers an open question, again and again while a guess was wrong.
func (q *solver) attempt(key any, at int, answer func() []Identity) []Identity {
	for i := 0; ; i++ {
		q.tries++
		q.runs[at] = q.tries
		q.low, q.missed = nobody, false
		ids := answer()
		if g, ok := q.guess[key]; ok && !slices.EqualFunc(g, ids, Identity.equal) {
			q.guess[key] = ids
			q.missed = true
		}
		if !q.missed || q.low < at {
			return ids
		}
		if i == attempts {
			return []Identity{unknown(unstable)}
		}
	}
}

// keep remembers an answer for as long as what it relies on stays the same.
func (q *solver) keep(key any, ids []Identity) {
	q.tied = append(q.tied, key)
	if q.spent {
		return
	}
	k := answered{ids: ids, at: q.low}
	if k.at >= 0 {
		k.try = q.runs[k.at]
	}
	q.kept[key] = k
}

// untie closes a circle: nothing in it relies on an open question any more.
func (q *solver) untie(key any, from int) (circle []any, wide bool) {
	delete(q.guess, key)
	seen := map[any]bool{key: true}
	for _, k := range q.tied[from:] {
		if !seen[k] {
			seen[k] = true
			circle = append(circle, k)
			delete(q.guess, k)
		}
	}
	q.tied = q.tied[:from]
	if len(circle) > widest {
		return nil, true
	}
	return circle, false
}

// inside reports whether a question of the circle of an answer is open.
func (q *solver) inside(f final) bool {
	return f.wide || slices.ContainsFunc(f.circle, func(k any) bool { _, open := q.asked[k]; return open })
}

// reuse takes a remembered answer for a question inside another.
func (q *solver) reuse(f final) []Identity {
	if q.steps+f.steps > longest || len(q.runs)+f.depth > deepest {
		return q.exceeded()
	}
	q.most, q.depth = max(q.most, q.steps+f.steps), max(q.depth, len(q.runs)+f.depth)
	q.steps++
	return f.ids
}

// exceeded gives up the outermost question.
func (q *solver) exceeded() []Identity {
	q.spent = true
	q.rely(-1)
	return []Identity{unknown(tooMuch)}
}

// equal reports whether two answers say the same, and rely on the same.
func (id Identity) equal(other Identity) bool {
	return id.Outcome == other.Outcome && id.Decl == other.Decl && id.Reason == other.Reason && id.dir == other.dir && id.FullName() == other.FullName() &&
		id.Binding == other.Binding && id.from == other.from && id.itself == other.itself && id.certain == other.certain && id.silent == other.silent &&
		alike(id.Assumed, other.Assumed) && alike(id.Placed, other.Placed) && alike(id.Candidates, other.Candidates) && alike(id.Writes, other.Writes)
}

// alike reports whether two lists hold the same, in any order.
func alike[T comparable](a, b []T) bool {
	holds := func(list []T) func(T) bool { return func(v T) bool { return slices.Contains(list, v) } }
	return all(a, holds(b)) && all(b, holds(a))
}
