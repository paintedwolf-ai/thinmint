package resolve

import (
	"reflect"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestStoredEvidence(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"a.py": "def echo(x):\n    return x #1\n"})
	n := at(t, p, "a.py", "#1", "x")
	check := func(f final, compact bool) {
		t.Helper()
		v := new(answerStore).stored("answer", f)
		if _, ok := v.(compactAnswer); ok != compact {
			t.Errorf("stored %+v as %T", f, v)
		}
		if got := readFinal(v); !reflect.DeepEqual(got, f) {
			t.Errorf("restored %+v, want %+v", got, f)
		}
	}
	f := final{id: Identity{
		Outcome: Definite, Decl: n, Binding: Binding{Scope: n, Name: "x"},
		from: current, flags: flagCertain | flagSilent,
	}, steps: 17, depth: 5}
	check(f, true)
	check(final{id: unknown(tooMuch), steps: longest + 1}, true)
	check(final{id: f.id, circle: []any{"back"}}, false)
	check(final{id: f.id, wide: true}, false)
	check(final{id: Identity{Members: []string{}}}, true)
	f.id.Outcome, f.id.flags = External, flagReceiver
	f.id.Module, f.id.Members, f.id.style = "store", []string{"Item", "price"}, style{separator: "::"}
	check(f, true)
	f.id.Assumed = []Assumption{}
	check(f, false)
	f.id.Assumed = []Assumption{{At: n}}
	check(f, false)
	f.id.Assumed, f.id.Candidates = nil, []syntax.Node{n}
	check(f, false)
	check(final{id: Identity{also: []route{{module: "m"}}}}, false)
	check(final{id: Identity{Writes: []syntax.Node{n}}}, false)
	check(final{id: Identity{Placed: []Assumption{{At: n}}}}, false)
}

func TestStoredCostInsideAnotherQuestion(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		steps, depth int
		want         string
	}{
		{longest - 1, deepest - 1, untyped},
		{longest, deepest - 1, tooMuch},
		{longest - 1, deepest, tooMuch},
	} {
		store := &answerStore{}
		store.Store("inner", store.stored("inner", final{id: unknown(untyped), steps: c.steps, depth: c.depth}))
		q := solverFor(store)
		id := solve(&q, "outer", Identity{}, func() Identity {
			return solve(&q, "inner", Identity{}, func() Identity {
				t.Fatal("recomputed a settled answer")
				return Identity{}
			})
		})
		if id.Reason != c.want {
			t.Errorf("steps %d depth %d: got %q, want %q", c.steps, c.depth, id.Reason, c.want)
		}
	}
}

func TestStoredIdentityReadCost(t *testing.T) {
	p := project(t, nil, map[string]string{"a.py": "def echo(x):\n    return x #1\n"})
	n := at(t, p, "a.py", "#1", "x")
	want := p.Identity(n)
	q := p.query()
	var got Identity
	const reads = 128
	allocs := testing.AllocsPerRun(5, func() {
		for range reads {
			got = q.identity(n)
		}
	})
	if got.Binding.Name != "x" || !reflect.DeepEqual(got, want) || q.tries != 0 {
		t.Fatalf("got %+v after %d attempts, want cached %+v", got, q.tries, want)
	}
	if allocs >= reads {
		t.Errorf("%d reads of one settled identity took %.0f allocations", reads, allocs)
	}
}

func TestConcurrentStoredIdentity(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"a.py": "def echo(x):\n    return x #1\n"})
	n := at(t, p, "a.py", "#1", "x")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			a := p.Identity(n)
			b := p.query().identity(n)
			if a.Binding.Name != "x" || !reflect.DeepEqual(a, b) {
				t.Errorf("direct %+v, via solver %+v", a, b)
			}
		})
	}
	wg.Wait()
}

func TestSharedAnswerStorage(t *testing.T) {
	base, next := new(Program), new(Program)
	f := final{id: unknown(untyped), steps: 7, depth: 2}
	base.answers.Store("k", base.answers.stored("k", f))
	var box any
	cost := func() float64 {
		return testing.AllocsPerRun(20, func() { box = next.answers.stored("k", f) })
	}
	alone := cost()
	release := next.ShareAnswers(base)
	if shared := cost(); shared >= alone || !reflect.DeepEqual(readFinal(box), f) {
		t.Fatalf("allocations alone %v, together %v, got %+v", alone, shared, box)
	}
	for _, other := range []final{
		{id: f.id, steps: 8, depth: 2},
		{id: f.id, steps: 7, depth: 3},
		{id: Identity{Reason: untyped, flags: flagSilent}, steps: 7, depth: 2},
		{id: Identity{Reason: untyped, Members: []string{}}, steps: 7, depth: 2},
		{id: f.id, steps: 7, depth: 2, circle: []any{"k"}},
	} {
		if got := readFinal(next.answers.stored("k", other)); !reflect.DeepEqual(got, other) {
			t.Errorf("stored %+v, want %+v", got, other)
		}
	}
	release()
	if next.answers.peer != nil || cost() != alone {
		t.Fatal("retained access to base storage")
	}
}

func TestSharedStorageRequiresIndependentAnswers(t *testing.T) {
	t.Parallel()
	base, next := new(Program), new(Program)
	defer next.ShareAnswers(base)()
	const key = "name"
	ask := func(p *Program, reason string) Identity {
		q := solverFor(&p.answers)
		return solve(&q, key, Identity{}, func() Identity { return unknown(reason) })
	}
	ask(base, "previous")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if id := ask(next, "current"); id.Reason != "current" {
				t.Errorf("current used %v", id)
			}
			if id := ask(base, "unexpected"); id.Reason != "previous" {
				t.Errorf("base used %v", id)
			}
		})
	}
	wg.Wait()
}

func TestSharedStorageKeepsListsLocal(t *testing.T) {
	t.Parallel()
	base, next := new(Program), new(Program)
	defer next.ShareAnswers(base)()
	for _, members := range [][]string{{"x"}, make([]string, 0, 1)} {
		old := final{id: Identity{Members: members}}
		base.answers.Store("name", base.answers.stored("name", old))
		if got := readFinal(next.answers.stored("name", final{})); got.id.Members != nil {
			t.Fatal("inherited a member list from the base")
		}
		now := final{id: Identity{Members: make([]string, len(members), 1)}}
		copy(now.id.Members, members)
		got := readFinal(next.answers.stored("name", now))
		if !reflect.DeepEqual(got, now) {
			t.Fatalf("stored %+v, want %+v", got, now)
		}
		members[:1][0] = "changed"
		if got.id.Members[:1][0] == "changed" {
			t.Fatal("shared mutable member storage")
		}
	}
}
