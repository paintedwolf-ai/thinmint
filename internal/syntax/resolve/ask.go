package resolve

import (
	"math"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// query answers one question and those it leads to. A question that leads back
// to itself is answered as far as it is known until then.
type query struct {
	*Program
	asked  map[any]int      // the questions that are being answered, by how deep they are
	runs   []int            // the number of the attempt at each of them
	kept   map[any]answered // answers that hold as long as a question around them is open
	guess  map[any]Identity // what a question that led back to itself was taken to give
	tries  int
	steps  int
	missed bool // a guess was wrong

	// The outermost and the innermost open question that the current answer
	// relies on.
	low, high int

	listing bool         // the heirs of all classes are being listed
	relied  []Assumption // what the outermost answers assume
}

type ask struct {
	node syntax.Node
	typ  bool
}

// visit asks what a file or a module gives for a name.
type visit struct {
	file *file
	node syntax.Node // a module inside the file
	name string
	role role
}

type answered struct {
	id        Identity
	low, high int
	at, try   int // it holds during this attempt at the question of this depth, or always if at is negative
}

const (
	deepest  = 600
	longest  = 200_000 // questions behind one answer
	attempts = 12
	nobody   = math.MaxInt

	tooMuch  = "it depends on too many other names"
	itsOwn   = "it refers to itself"
	unstable = "what it depends on refers back to it"
)

func (p *Program) query() *query {
	return &query{Program: p, asked: map[any]int{}, kept: map[any]answered{}, guess: map[any]Identity{}, low: nobody, high: -1}
}

// rely notes that the current answer depends on open questions.
func (q *query) rely(low, high int) { q.low, q.high = min(q.low, low), max(q.high, high) }

// closed reports whether nothing that is still open can change the answer.
func (q *query) closed() bool { return q.low == nobody }

// once remembers an answer for every query, unless it depends on a question
// that is still open.
func (q *query) once(a ask, answer func(syntax.Node) Identity) Identity {
	if !a.node.Valid() {
		return unknown("nothing is written here")
	}
	id, ok := Identity{}, false
	if got, found := q.answers.Load(a); found {
		id, ok = got.(Identity), true
	}
	if !ok {
		var final bool
		id, final = q.answer(a, unknown(itsOwn), false, func() Identity { return q.placed(answer(a.node)) })
		if final {
			q.answers.Store(a, id)
		}
	}
	if len(q.runs) == 0 && id.Outcome != Unknown {
		q.relied = also(q.relied, id.Assumed)
	}
	return id
}

// among modules that pass on each other's names, a name is what the first of
// them that has it gives. So the search starts from none, and is repeated until
// no module gives more than it was taken to.
func (q *query) passing(v visit, first Identity, answer func() Identity) Identity {
	id, _ := q.answer(v, first, true, answer)
	return id
}

// answer gives first where the question is open already. repeat tries again
// with what came out, if that is something else. final says that the answer
// depends on nothing that is open.
func (q *query) answer(key any, first Identity, repeat bool, answer func() Identity) (id Identity, final bool) {
	if at, ok := q.asked[key]; ok {
		q.rely(at, at)
		if !repeat {
			return first, false
		}
		if _, ok := q.guess[key]; !ok {
			q.guess[key] = first
		}
		return q.guess[key], false
	}
	if k, ok := q.kept[key]; ok && (k.at < 0 || k.at < len(q.runs) && q.runs[k.at] == k.try) {
		q.rely(k.low, k.high)
		return k.id, k.low == nobody
	}
	at := len(q.runs)
	if q.steps++; q.steps > longest || at > deepest {
		q.rely(-1, -1)
		return unknown(tooMuch), false
	}
	low, high, missed := q.low, q.high, q.missed
	q.asked[key] = at
	q.runs = append(q.runs, 0)
	for i := 0; ; i++ {
		q.tries++
		q.runs[at] = q.tries
		q.low, q.high, q.missed = nobody, -1, false
		id = answer()
		if g, ok := q.guess[key]; repeat && ok && !g.equal(id) {
			q.guess[key] = id
			q.missed = true
		}
		if !q.missed || q.low < at {
			break
		}
		if i == attempts {
			id = unknown(unstable)
			break
		}
	}
	delete(q.asked, key)
	q.runs = q.runs[:at]
	if final = q.low >= at; final {
		q.low, q.high, q.missed = nobody, -1, false
	}
	q.high = min(q.high, at-1)
	k := answered{id: id, low: q.low, high: q.high, at: q.high}
	if repeat && k.low >= 0 && !final {
		k.high, k.at = k.low, k.low
	}
	if k.at >= 0 {
		k.try = q.runs[k.at]
	}
	q.kept[key] = k
	q.low, q.high, q.missed = min(low, k.low), max(high, k.high), missed || q.missed
	return id, final
}

func (id Identity) equal(other Identity) bool {
	return id.Outcome == other.Outcome && id.Decl == other.Decl && id.Reason == other.Reason && id.dir == other.dir && id.FullName() == other.FullName()
}
