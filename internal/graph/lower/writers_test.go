package lower

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The values that stand for several writers lead to exactly the calls between
// two points, however the losses before them branched and came together.
func TestWritersBetweenTwoPoints(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for round := range 30 {
		w := &ways{maker: &maker{test: &graph.Test{}, about: map[*graph.Value]about{}}, memory: newMemory()}
		at := map[*graph.Value]int{}
		var all []*loss
		for i := range 200 {
			var before []*loss
			for range min(len(all), 1+random.IntN(8)/6) {
				before = append(before, all[len(all)-1-random.IntN(min(len(all), 6))])
			}
			if len(before) == 2 && before[0] != before[1] {
				all = append(all, w.newLoss(nil, before...))
				continue
			}
			by := &graph.Value{Raw: fmt.Sprint(i), Origin: &graph.Operation{}}
			l := w.newLoss(by, before[:min(len(before), 1)]...)
			at[by], all = l.at, append(all, l)
		}
		for range 300 {
			l := all[random.IntN(len(all))]
			after, before := random.IntN(l.at+1), math.MaxInt
			if random.IntN(3) == 0 {
				before = after + random.IntN(l.at+1)
			}
			want := map[*graph.Value]bool{}
			for todo, seen := []*loss{l}, map[*loss]bool{}; len(todo) > 0; {
				x := todo[0]
				if todo = todo[1:]; seen[x] {
					continue
				}
				seen[x] = true
				if x.by != nil && x.at > after && x.at < before {
					want[x.by] = true
				}
				todo = append(todo, x.before...)
			}
			got, seen, last := map[*graph.Value]bool{}, map[*graph.Value]bool{}, 0
			var follow func(v *graph.Value)
			follow = func(v *graph.Value) {
				if seen[v] {
					return
				}
				seen[v] = true
				if at[v] > 0 {
					got[v], last = true, max(last, at[v])
				}
				for _, d := range v.Deps {
					follow(d)
				}
			}
			parts := l.between(after, before)
			for _, p := range parts {
				follow(p.all)
			}
			if len(got) != len(want) {
				t.Fatalf("round %d: %d writers between %d and %d, not %d", round, len(got), after, before, len(want))
			}
			for v := range want {
				if !got[v] {
					t.Fatalf("round %d: %s is missing between %d and %d", round, v.Raw, after, before)
				}
			}
			if len(parts) > 0 && (parts[0].at != last || at[parts[0].last] != last) {
				t.Fatalf("round %d: the first is at %d, and the last writer at %d", round, parts[0].at, last)
			}
		}
		if n := len(w.test.Values); n > 3*len(all) {
			t.Errorf("round %d: %d values for %d losses", round, n, len(all))
		}
	}
}

// newWalk is a walk of nothing, with an object that has a member.
func newWalk() (*state, *slot) {
	values, places := &maker{test: &graph.Test{}, about: map[*graph.Value]about{}}, newMemory()
	w := &state{maker: values, memory: places, scope: scope{ways: ways{maker: values, memory: places, now: flow{paths: []path{{}}, env: &env{}}}}}
	return w, w.memberSlot(w.keep(&graph.Value{Raw: "a"}), "n")
}

// A place that is known again on one path can come together with a loss from
// before that on another path, which is the first one of its object.
func TestLossFromBeforeAPlaceWasKnown(t *testing.T) {
	w, n := newWalk()
	call := w.keep(&graph.Value{Raw: "call", Origin: &graph.Operation{}})
	start := w.now.env
	w.now.env = start.push()
	w.loseAt(n.losses, call)
	lost := w.now.env
	w.now.env = start.push()
	w.put(w.now.env, n, w.keep(&graph.Value{Raw: "1"}))
	w.joinLoss(w.now.env, n.losses, lost, w.now.env)
	w.now.env.lose(n.losses, w.newLoss(nil, w.now.env.cell(n.losses).loss))
	got := w.now.env.get(n)
	if !got.Unknown || len(got.Deps) != 2 || got.Deps[0] != call || got.Deps[1].Raw != "1" {
		t.Errorf("the member is %+v", got)
	}
}

// What a member may be leads to exactly the calls that may have written it since
// it was known, on some path.
func TestAMemberLeadsToItsWriters(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	calls := func(v *graph.Value) map[*graph.Value]bool {
		out, seen := map[*graph.Value]bool{}, map[*graph.Value]bool{}
		for todo := []*graph.Value{v}; len(todo) > 0; {
			x := todo[0]
			if todo = todo[1:]; seen[x] {
				continue
			}
			seen[x] = true
			if x.Kind == "call" {
				out[x] = true
			}
			todo = append(todo, x.Deps...)
		}
		return out
	}
	for round := range 200 {
		w, n := newWalk()
		w.put(w.now.env, n, w.keep(&graph.Value{Raw: "0"}))
		var run func(depth int, want map[*graph.Value]bool) map[*graph.Value]bool
		run = func(depth int, want map[*graph.Value]bool) map[*graph.Value]bool {
			for range 1 + random.IntN(6) {
				switch k := random.IntN(8); {
				case k < 3:
					by := w.keep(&graph.Value{Kind: "call", Origin: &graph.Operation{}})
					w.loseAt(n.losses, by)
					want = maps.Clone(want)
					want[by] = true
				case k == 3:
					w.put(w.now.env, n, w.keep(&graph.Value{Raw: "1"}))
					want = map[*graph.Value]bool{}
				case k < 6 && depth < 4:
					base, both := w.now.env, map[*graph.Value]bool{}
					var arms []flow
					for range 2 {
						w.now = flow{paths: []path{{}}, env: base.push()}
						maps.Copy(both, run(depth+1, want))
						arms = append(arms, w.now)
					}
					w.now, want = w.join(base, arms...), both
				default:
					if got := calls(w.now.env.get(n)); !maps.Equal(got, want) {
						t.Fatalf("round %d: it leads to %d calls, not to %d", round, len(got), len(want))
					}
				}
			}
			return want
		}
		want := run(0, map[*graph.Value]bool{})
		if got := calls(w.now.env.get(n)); !maps.Equal(got, want) {
			t.Fatalf("round %d: in the end it leads to %d calls, not to %d", round, len(got), len(want))
		}
	}
}

// summarizer.addWrite deduplicates bindings in first-seen order without losing
// distinct bindings that share a name in different scopes/modules.
func TestSummarizerAddWriteDeduplicates(t *testing.T) {
	b := &summarizer{Lowerer: with(nil), out: &summary{}}
	w1 := resolve.Binding{Module: "m1", Name: "x"}
	w2 := resolve.Binding{Module: "m2", Name: "x"}
	w3 := resolve.Binding{Module: "m1", Name: "y"}
	for _, w := range []resolve.Binding{w1, w2, w1, w3, w2, w1} {
		b.addWrite(b.summaries.binding(w))
	}
	if len(b.out.writes) != 3 || *b.out.writes[0] != w1 || *b.out.writes[1] != w2 || *b.out.writes[2] != w3 {
		t.Fatalf("writes = %+v, want [%+v %+v %+v]", b.out.writes, w1, w2, w3)
	}
}
