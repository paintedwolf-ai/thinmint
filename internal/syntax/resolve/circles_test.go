package resolve

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// graph says which questions each question asks. One gives the first answer that
// it gets, or its own name if it is told that, or else is unknown.
type graph struct {
	asks map[string][]string
	own  map[string]bool
}

func (g graph) ask(q *solver, name string) Identity {
	return q.answer(name, unknown(itsOwn), func() Identity {
		out := unknown(untyped)
		for _, other := range g.asks[name] {
			if id := g.ask(q, other); out.Outcome == Unknown && id.Outcome != Unknown {
				out = id
			}
		}
		if out.Outcome == Unknown && g.own[name] {
			return Identity{Outcome: External, Members: []string{name}}
		}
		return out
	})
}

func (g graph) shown(q *solver, name string) string {
	if id := g.ask(q, name); id.Outcome == Unknown {
		return id.Reason
	} else {
		return id.FullName()
	}
}

// A question that takes too many others is unknown, also if those were answered
// before.
func TestLengthOfAnAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		many int
		want string
	}{{longest - 1, "0"}, {longest, tooMuch}} {
		g := graph{asks: map[string][]string{}, own: map[string]bool{"0": true}}
		for i := range c.many {
			g.asks["top"] = append(g.asks["top"], fmt.Sprint(i))
		}
		if got := g.shown(newSolver(&sync.Map{}), "top"); got != c.want {
			t.Errorf("%d others: got %q, want %q", c.many, got, c.want)
		}
		store := &sync.Map{}
		for i := range c.many {
			g.ask(newSolver(store), fmt.Sprint(i))
		}
		if got := g.shown(newSolver(store), "top"); got != c.want {
			t.Errorf("%d others that were answered before: got %q, want %q", c.many, got, c.want)
		}
	}
}

// Each of two questions gives what the other has, or its own. Which one that is
// depends on where the circle is entered, and must not depend on what was asked
// before, however many others are in the circle.
func TestSizeOfACircle(t *testing.T) {
	t.Parallel()
	for _, others := range []int{0, 10, widest + 1} {
		g := graph{asks: map[string][]string{"a": {"b"}, "b": {"a"}}, own: map[string]bool{"a": true, "b": true}}
		for i := range others {
			name := fmt.Sprint(i)
			g.asks["a"], g.asks[name] = append(g.asks["a"], name), []string{"a"}
		}
		want := g.shown(newSolver(&sync.Map{}), "b")
		if want != "a" {
			t.Errorf("%d others: asked first, b gives %q", others, want)
		}
		store := &sync.Map{}
		if first := g.shown(newSolver(store), "a"); first == want {
			t.Errorf("%d others: a gives %q as well, so the order would not show", others, first)
		}
		if got := g.shown(newSolver(store), "b"); got != want {
			t.Errorf("%d others: after a, b gives %q, and asked first %q", others, got, want)
		}
	}
}

// Near the step limit, a question in a cycle that exceeds longest must not
// poison another member of the same cycle whose own cold evaluation succeeds.
// Cold, forward, reversed, and concurrent queries must agree.
func TestNearLimitCycleOrderIndependence(t *testing.T) {
	t.Parallel()
	// Build a cycle a -> b -> a where a also has a fan-out of longest-1 leaves
	// so asking a exceeds longest (hits tooMuch), while asking b asks a which
	// loops back to b? Instead, have a ask b first (putting b in a's circle),
	// then ask enough leaves to push a over longest; b asks a? No: if b asks a,
	// b also traverses a's leaves unless b short-circuits or has fewer steps.
	// Here a asks b (so b is in a's circle) then asks longest leaves (so a hits
	// tooMuch), while b asks c (which takes 1 step) and a only when needed —
	// wait: graph.ask evaluates all edges in g.asks[name]! So make a have
	// longest-2 leaves + b (total > longest when a also triggers a second
	// attempt via b's guess changing), while b asks a after getting its own?
	// Even cleaner: custom cycle where a hits tooMuch after visiting b, while
	// b succeeds cold when entered first (b takes 2 steps and stops once it has
	// a Definite answer, never asking a? No, b must ask a so store.Load(a) runs!).
	// Make a visit b (1 step) then fan out into longest leaves (hits tooMuch).
	// Make b visit a? If b visits a, a visits b (cached/open, 1 step) and STILL
	// fans out into longest leaves, unless a's fan-out depends on b's answer!
	// When a is asked first: b returns guess (unknown), so a falls back to its
	// longest-leaf fan-out and hits tooMuch.
	// When b is asked first: b resolves its own answer ("b") before asking a?
	// No: if b asks a first, a sees b's guess (unknown) -> hits tooMuch too.
	// Instead, have b provide "b" on pass 1 and then ask a on pass 2 (or have a
	// check b: when b is open with guess="b_first", a returns immediately!).
	ask := func(q *solver, name string) Identity {
		var run func(string) Identity
		run = func(k string) Identity {
			first := unknown(itsOwn)
			if k == "b" {
				first = Identity{Outcome: External, Members: []string{"b"}}
			}
			return q.answer(k, first, func() Identity {
				switch k {
				case "a":
					// Ask b first so b is in a's circle.
					if id := run("b"); id.Outcome == External && id.FullName() == "b" {
						return id
					}
					for i := range longest + 1 {
						run(fmt.Sprintf("leaf_%d", i))
					}
					return Identity{Outcome: External, Members: []string{"a"}}
				case "b":
					// Ask a; when b is open, a sees b's guess ("b") and finishes
					// in 2 steps without touching the leaves. When a is asked
					// first, b's own body asks a (getting guess=itsOwn) and
					// returns unknown on pass 1, causing a to touch all leaves
					// and exceed longest!
					if id := run("a"); id.Outcome == External {
						return id
					}
					return unknown(untyped)
				default:
					return unknown(untyped)
				}
			})
		}
		return run(name)
	}
	shown := func(store *sync.Map, name string) string {
		id := ask(newSolver(store), name)
		if id.Outcome == Unknown {
			return id.Reason
		}
		return id.FullName()
	}

	coldA := shown(&sync.Map{}, "a")
	coldB := shown(&sync.Map{}, "b")
	if coldA != tooMuch || coldB != "b" {
		t.Fatalf("unexpected cold baseline: a=%q b=%q (want %q, %q)", coldA, coldB, tooMuch, "b")
	}

	// Forward: a then b on shared store.
	fwd := &sync.Map{}
	if gotA, gotB := shown(fwd, "a"), shown(fwd, "b"); gotA != coldA || gotB != coldB {
		t.Errorf("forward (a then b): got a=%q b=%q, want cold a=%q b=%q", gotA, gotB, coldA, coldB)
	}

	// Reversed: b then a on shared store.
	rev := &sync.Map{}
	if gotB, gotA := shown(rev, "b"), shown(rev, "a"); gotA != coldA || gotB != coldB {
		t.Errorf("reversed (b then a): got a=%q b=%q, want cold a=%q b=%q", gotA, gotB, coldA, coldB)
	}

	// Concurrent: 16 goroutines querying a and b on one shared store.
	shared := &sync.Map{}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				if got := shown(shared, "a"); got != coldA {
					t.Errorf("concurrent a: got %q, want %q", got, coldA)
				}
				if got := shown(shared, "b"); got != coldB {
					t.Errorf("concurrent b: got %q, want %q", got, coldB)
				}
			} else {
				if got := shown(shared, "b"); got != coldB {
					t.Errorf("concurrent b: got %q, want %q", got, coldB)
				}
				if got := shown(shared, "a"); got != coldA {
					t.Errorf("concurrent a: got %q, want %q", got, coldA)
				}
			}
		}(i)
	}
	wg.Wait()
}

// Every layer asks the next one twice. The second time it has the answer already,
// both inside a circle that is still open and where each layer is a closed one.
func TestNoQuestionIsAnsweredTwice(t *testing.T) {
	t.Parallel()
	const layers = 40
	open, closed := graph{asks: map[string][]string{}}, graph{asks: map[string][]string{}}
	for i := range layers {
		here, next := fmt.Sprint(i), fmt.Sprint(i+1)
		open.asks[here] = []string{next, next}
		closed.asks[here] = []string{"back" + here, next, next}
		closed.asks["back"+here] = []string{here}
	}
	last := fmt.Sprint(layers)
	open.asks[last], open.own = []string{"0", "end"}, map[string]bool{"end": true}
	closed.own = map[string]bool{last: true}
	for name, c := range map[string]struct {
		graph
		want string
	}{"one open circle": {open, "end"}, "a circle in each layer": {closed, last}} {
		q := newSolver(&sync.Map{})
		if got := c.shown(q, "0"); got != c.want || q.tries > 10*layers {
			t.Errorf("%s: got %q after %d tries, want %q", name, got, q.tries, c.want)
		}
	}
}

// Functions that call each other in layers, as those of a parser do. The work
// grows with their number, and not with the number of ways through them.
func TestNoQuestionOfASourceIsAnsweredTwice(t *testing.T) {
	t.Parallel()
	const layers = 16
	for name, c := range map[string]struct{ layer, last string }{
		"one circle around all": {
			"def f%[1]d(n):\n    if n: return g%[1]d(n)\n    return h%[1]d(n)\ndef g%[1]d(n): return f%[2]d(n)\ndef h%[1]d(n): return f%[2]d(n)\n",
			"def f%d(n):\n    if n: return f0(n)\n    return Tax()\n",
		},
		"a circle in each layer": {
			"def f%[1]d(n):\n    if n: return g%[1]d(n)\n    return f%[2]d(n)\ndef g%[1]d(n):\n    if n: return f%[1]d(n)\n    return f%[2]d(n)\n",
			"def f%d(n): return Tax()\n",
		},
	} {
		var b strings.Builder
		b.WriteString("class Tax:\n    def same(self): return self\n")
		for i := range layers {
			fmt.Fprintf(&b, c.layer, i, i+1)
		}
		fmt.Fprintf(&b, c.last, layers)
		b.WriteString("f0(1).same()  #1\n")
		p := project(t, nil, map[string]string{"t.py": b.String()})
		q := p.query()
		id := q.identity(at(t, p, "t.py", "#1", "f0(1).same"))
		if said(id) != "t.py:2 function" || q.tries > 60*layers {
			t.Errorf("%s: got %s (%s) after %d questions", name, said(id), id.Reason, q.tries)
		}
		t.Logf("%s: %d questions", name, q.tries)
	}
}
