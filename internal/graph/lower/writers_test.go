package lower

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
