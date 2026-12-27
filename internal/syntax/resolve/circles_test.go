package resolve

import (
	"fmt"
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
	return solve(q, name, unknown(itsOwn), func() Identity {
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
		if got := g.shown(new(solverFor(&answerStore{})), "top"); got != c.want {
			t.Errorf("%d others: got %q, want %q", c.many, got, c.want)
		}
		store := &answerStore{}
		for i := range c.many {
			g.ask(new(solverFor(store)), fmt.Sprint(i))
		}
		if got := g.shown(new(solverFor(store)), "top"); got != c.want {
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
		want := g.shown(new(solverFor(&answerStore{})), "b")
		if want != "a" {
			t.Errorf("%d others: asked first, b gives %q", others, want)
		}
		store := &answerStore{}
		if first := g.shown(new(solverFor(store)), "a"); first == want {
			t.Errorf("%d others: a gives %q as well, so the order would not show", others, first)
		}
		if got := g.shown(new(solverFor(store)), "b"); got != want {
			t.Errorf("%d others: after a, b gives %q, and asked first %q", others, got, want)
		}
	}
}

// In cycle a <-> b, querying a first enters the leaf fan-out and exceeds
// longest, while querying b first resolves in two steps from b's initial guess.
// Retaining f.circle on spent answers ensures a's cached tooMuch does not
// poison b on the same store across forward, reversed, and concurrent queries.
func TestNearLimitCycleOrderIndependence(t *testing.T) {
	t.Parallel()
	ask := func(q *solver, name string) Identity {
		var run func(string) Identity
		run = func(k string) Identity {
			first := unknown(itsOwn)
			if k == "b" {
				first = Identity{Outcome: External, Members: []string{"b"}}
			}
			return solve(q, k, first, func() Identity {
				switch k {
				case "a":
					if id := run("b"); id.Outcome == External && id.FullName() == "b" {
						return id
					}
					for i := range longest + 1 {
						run(fmt.Sprintf("leaf_%d", i))
					}
					return Identity{Outcome: External, Members: []string{"a"}}
				case "b":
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
	shown := func(store *answerStore, name string) string {
		id := ask(new(solverFor(store)), name)
		if id.Outcome == Unknown {
			return id.Reason
		}
		return id.FullName()
	}

	coldA := shown(&answerStore{}, "a")
	coldB := shown(&answerStore{}, "b")
	if coldA != tooMuch || coldB != "b" {
		t.Fatalf("unexpected cold baseline: a=%q b=%q (want %q, %q)", coldA, coldB, tooMuch, "b")
	}

	// Forward: a then b on shared store.
	fwd := &answerStore{}
	if gotA, gotB := shown(fwd, "a"), shown(fwd, "b"); gotA != coldA || gotB != coldB {
		t.Errorf("forward (a then b): got a=%q b=%q, want cold a=%q b=%q", gotA, gotB, coldA, coldB)
	}

	// Reversed: b then a on shared store.
	rev := &answerStore{}
	if gotB, gotA := shown(rev, "b"), shown(rev, "a"); gotA != coldA || gotB != coldB {
		t.Errorf("reversed (b then a): got a=%q b=%q, want cold a=%q b=%q", gotA, gotB, coldA, coldB)
	}

	// Concurrent: 16 goroutines querying a and b on one shared store.
	shared := &answerStore{}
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
		q := new(solverFor(&answerStore{}))
		if got := c.shown(q, "0"); got != c.want || q.tries > 10*layers {
			t.Errorf("%s: got %q after %d tries, want %q", name, got, q.tries, c.want)
		}
	}
}

// Star-import modules that refer to each other in layers. The work grows with
// their number, and not with the number of ways through them.
func TestNoQuestionOfASourceIsAnsweredTwice(t *testing.T) {
	t.Parallel()
	const layers = 16
	for _, name := range []string{"one circle around all", "a circle in each layer"} {
		files := map[string]string{
			"t.py": "from m_0 import *\ntax()  #1\n",
		}
		for i := range layers {
			if name == "one circle around all" {
				files[fmt.Sprintf("m_%d.py", i)] = fmt.Sprintf("from g_%d import *\nfrom h_%d import *\n", i, i)
				files[fmt.Sprintf("g_%d.py", i)] = fmt.Sprintf("from m_%d import *\n", i+1)
				files[fmt.Sprintf("h_%d.py", i)] = fmt.Sprintf("from m_%d import *\n", i+1)
			} else {
				files[fmt.Sprintf("m_%d.py", i)] = fmt.Sprintf("from g_%d import *\nfrom m_%d import *\n", i, i+1)
				files[fmt.Sprintf("g_%d.py", i)] = fmt.Sprintf("from m_%d import *\nfrom m_%d import *\n", i, i+1)
			}
		}
		if name == "one circle around all" {
			files[fmt.Sprintf("m_%d.py", layers)] = "from m_0 import *\ndef tax(): pass\n"
		} else {
			files[fmt.Sprintf("m_%d.py", layers)] = "def tax(): pass\n"
		}
		want := fmt.Sprintf("m_%d.py:1 function", layers)
		if name == "one circle around all" {
			want = fmt.Sprintf("m_%d.py:2 function", layers)
		}
		p := project(t, nil, files)
		q := p.query()
		id := q.identity(at(t, p, "t.py", "#1", "tax"))
		if said(id) != want || q.tries > 60*layers {
			t.Errorf("%s: got %s (%s) after %d tries, want %s", name, said(id), id.Reason, q.tries, want)
		}
		t.Logf("%s: %d tries", name, q.tries)
	}
}
