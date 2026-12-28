package lower

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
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

type writingChildren struct {
	written
	direct map[syntax.Node][]resolve.Binding
}

func (c writingChildren) Touches(n syntax.Node) resolve.Touch {
	return resolve.Touch{Writes: c.direct[n], Complete: true}
}

// Both callers inherit the same child writes in different orders. Each
// filters out its own local and retains the same-named one in the other scope.
func TestSharedChildWrites(t *testing.T) {
	for _, surface := range language.Surfaces() {
		t.Run(surface.Name, func(t *testing.T) {
			tree := st.File(t, surface, "example",
				st.Func("first", on("left"), on("right")),
				st.Func("second", on("right"), on("left")),
				st.Func("left"), st.Func("right"))
			fn := tree.Root().All(syntax.PartItems)
			x, y := resolve.Binding{Scope: fn[0], Name: "v"}, resolve.Binding{Scope: fn[1], Name: "v"}
			a, b := resolve.Binding{Module: "alpha", Name: "v"}, resolve.Binding{Module: "beta", Name: "v"}
			source := writingChildren{written{tree.Root()}, map[syntax.Node][]resolve.Binding{fn[2]: {x, y, a}, fn[3]: {b, a, y}}}
			l := with(source)
			read := func(view *Lowerer, i int) *summary {
				s := &summarizer{Lowerer: view, rules: &surface.Rules, partial: map[syntax.Node]*summary{}}
				return s.summarize(fn[i])
			}
			var wg sync.WaitGroup
			var got [8]*summary
			for i := range got {
				wg.Go(func() { got[i] = read(l.running(nil).noting(&resolve.Assumptions{}), i%2) })
			}
			wg.Wait()
			for i, s := range got {
				want := [][]resolve.Binding{{y, a, b}, {b, a, x}}[i%2]
				if !slices.EqualFunc(s.writes, want, func(p *resolve.Binding, b resolve.Binding) bool { return *p == b }) {
					t.Fatalf("caller %d lost scope or order: %v, want %v", i, s.writes, want)
				}
				if s.writes[1] != got[0].writes[1] {
					t.Fatal("one scan retained multiple copies of the same binding")
				}
			}
			if read(with(source), 0).writes[1] == got[0].writes[1] {
				t.Fatal("independent scans shared binding storage")
			}
			checkActiveWriter(t, read(l, 2), x, y)
		})
	}
}

// A reused summary must invalidate a different local when the active caller changes.
func checkActiveWriter(t *testing.T, child *summary, x, y resolve.Binding) {
	t.Helper()
	w, _ := newWalk()
	a, b := &frame{function: x.Scope}, &frame{function: y.Scope}
	sx, sy := w.slot(slot{frame: a, name: x}), w.slot(slot{frame: b, name: y})
	for _, pair := range []struct{ live, other *slot }{{sx, sy}, {sy, sx}} {
		w.frame = pair.live.frame
		old := w.keep(&graph.Value{Raw: "before"})
		w.set(pair.live, old)
		w.set(pair.other, old)
		writer := w.keep(&graph.Value{Origin: &graph.Operation{}})
		w.loseWritten(child, writer)
		if v := w.now.env.get(pair.live); v == nil || !v.Unknown || v.PossibleWriter != writer.Origin || w.now.env.get(pair.other) != old {
			t.Fatalf("wrong loss on switch to %v: %+v", w.frame.function.Name(), v)
		}
	}
}

// An unentered mutation must follow objects that exist. Reading the declaration
// for effect evidence later still has to see every pending writer.
func TestMutationBeforeFieldRead(t *testing.T) {
	for _, surface := range language.Surfaces() {
		t.Run(surface.Name, func(t *testing.T) {
			fn := st.File(t, surface, "example", st.Func("change")).Root().All(syntax.PartItems)[0]
			w, member := newWalk()
			c := call{walker: &walker{*w}}
			c.rules = &surface.Rules
			c.knowledge.maker = c.maker
			name := resolve.Binding{Name: "field"}
			s := c.slotOf(name)
			s.fieldWrites = &writings{}
			direct := &summary{changes: []changing{{of: aVariable, name: &name, at: fn}}}
			inside := &summary{changes: []changing{{of: aVariable, name: &name, at: fn, inside: true}}}
			first := c.keep(&graph.Value{Origin: &graph.Operation{}})
			second := c.keep(&graph.Value{Origin: &graph.Operation{}})
			spread{&c.state}.lose(s, first)
			other := &writings{}
			c.includeWrite(other, s)
			c.loseSame(other, second)
			count := len(c.test.Values)
			c.leaves(first, fn, direct, false)
			c.leaves(first, fn, inside, false)
			if len(c.test.Values) != count {
				t.Fatal("a mutation materialized an unread field")
			}
			effects := c.effects(fn, direct)
			if len(effects) != 1 || len(effects[0].Possible) != 1 {
				t.Fatal("missing possible effect", effects)
			}
			v := c.now.env.get(s)
			if v == nil || !v.Unknown || effects[0].Possible[0] != v || !slices.Contains(v.Deps, first) || !slices.Contains(v.Deps, second) {
				t.Fatal("a later read lost the field or a writer", v)
			}

			alias := c.memberSlot(v, "child")
			c.put(c.now.env, alias, member.object)
			before := c.keep(&graph.Value{Raw: "before"})
			c.put(c.now.env, member, before)
			clean := c.now.env
			c.now.env = clean.push()
			write := c.keep(&graph.Value{Origin: &graph.Operation{}})
			c.leaves(write, fn, inside, false)
			if got := c.now.env.get(member); got == nil || !got.Unknown || got.Was != before || got.PossibleWriter != write.Origin {
				t.Fatal("the materialized alias did not see its writer", got)
			}
			if clean.get(member) != before || clean.get(s) != v {
				t.Fatal("mutation crossed into the other branch")
			}
			c.now.env = clean.push()
			c.put(c.now.env, s, member.object)
			c.leaves(write, fn, direct, false)
			if got := c.now.env.get(member); got == nil || got.PossibleWriter != write.Origin {
				t.Fatal("a stored object did not see its writer", got)
			}
		})
	}
}

func TestContainerHoldersDuringWrite(t *testing.T) {
	w, field := newWalk()
	leaf, left, right := &graph.Value{}, &graph.Value{}, &graph.Value{}
	w.containers[leaf] = []*graph.Value{left, left, right}
	local := w.slot(slot{frame: &frame{}})
	m := spread{w}.mutation()
	check := func(want *slot) {
		t.Helper()
		if got := m.reachableHolder(leaf); got.slot != want || want != nil && got.root != w.now.env.kept(want) {
			t.Fatalf("got holder %v, want live slot %v", got, want)
		}
	}
	check(nil)
	w.discover(local, left)
	check(local)
	joined := &graph.Value{Kind: graph.JoinKind, Deps: []*graph.Value{right, &graph.Value{}}}
	w.put(w.now.env, field, joined)
	local.frame.over = true
	check(field)
	w.put(w.now.env, field, &graph.Value{})
	check(nil)
	w.put(w.now.env, field, right)
	check(field)
	w.loseAt(field.losses, &graph.Value{})
	check(nil)

	// Reading a pending loss on another path does not fill the current slot.
	pending := w.now.env.push().get(field)
	if m.reachableHolder(pending).slot != nil {
		t.Fatal("a pending value was already stored")
	}
	if w.now.env.get(field) != pending || m.reachableHolder(pending).slot != field {
		t.Fatal("lost the slot when its pending value was read")
	}
}

func TestMutationReachesThroughCycle(t *testing.T) {
	w, field := newWalk()
	a, b := &graph.Value{Kind: collectionKind}, &graph.Value{Kind: collectionKind}
	w.storedBy[a] = []*graph.Value{b, b}
	w.storedBy[b] = []*graph.Value{a}
	w.put(w.now.env, field, b)
	write := &graph.Value{Origin: &graph.Operation{}}
	spread{w}.mutation().loseMembers(a, write)
	got := w.now.env.kept(field)
	if got == nil || !got.Unknown || got.PossibleWriter != write.Origin || !slices.Contains(got.Deps, b) {
		t.Fatalf("lost mutation of aliased member: %v", got)
	}
}

func TestMutationCanAlsoReachTheWholeObject(t *testing.T) {
	for _, wholeFirst := range []bool{false, true} {
		w, field := newWalk()
		w.rules = &language.Rules{}
		w.knowledge.maker = w.maker
		before := w.keep(&graph.Value{Raw: "before"})
		w.put(w.now.env, field, before)
		written := &graph.Value{Origin: &graph.Operation{}}
		m := spread{w}.mutation()
		if wholeFirst {
			m.loseMembers(field.object, written)
		}
		m.loseInside(field.object, written)
		if !wholeFirst && w.now.env.get(field) != before {
			t.Fatal("the contents alone replaced the field")
		}
		alias := &graph.Value{}
		w.storedBy[alias] = []*graph.Value{field.object, field.object}
		m.loseMembers(alias, written)
		got := w.now.env.get(field)
		if !got.Unknown || got.Was != before || got.PossibleWriter != written.Origin {
			t.Fatalf("the other alias did not reach the field: %v", got)
		}
		m.loseMembers(field.object, written)
		if w.now.env.get(field) != got {
			t.Fatal("the same mutation replaced the field twice")
		}
	}
}

func TestWholeModuleLossInsideSkipsWalkWhenOverBudget(t *testing.T) {
	t.Parallel()
	w, _ := newWalk()
	root := &graph.Value{Kind: collectionKind}
	child := &graph.Value{Kind: collectionKind}
	root.Args = []*graph.Value{child}
	w.storedBy[child] = []*graph.Value{root}
	w.reached = map[string]bool{}
	w.ways.budget = 10
	w.cost.Work = 11
	wholeModuleLossInside(spread{w}, []*graph.Value{root})
	if w.cost.Work != 11 {
		t.Fatalf("over-budget wholeModuleLossInside still performed work: %d", w.cost.Work)
	}
	if len(w.test.Unknowns) == 0 {
		t.Fatalf("expected work limit unknown to be recorded")
	}
}

func TestRenewStoredByChainIsLinear(t *testing.T) {
	t.Parallel()
	w, _ := newWalk()
	w.rules = &language.Rules{}
	w.knowledge.maker = w.maker
	b := binder{walker: &walker{state: *w}}
	target := &graph.Value{Kind: "id", Name: "target"}
	unrelated := &graph.Value{Kind: "id", Name: "unrelated"}
	first := &graph.Value{Kind: collectionKind}
	b.about[first] = about{storage: recordStorage, sized: &extents{0, 0}}
	// Attach an overwritten byObject slot ("k") on the initial object and a
	// dynamic storedBy entry; subsequent real b.write renewals on "k" must
	// preserve target in O(1) per write without marking first in stored[] or
	// leaking the overwritten historical byObject field.
	holder := b.slot(slot{name: resolve.Binding{Name: "box"}})
	b.set(holder, first)
	b.set(b.memberSlot(first, "k"), unrelated)
	b.rememberStored(first, target)

	const steps = 100
	cur := first
	for i := 0; i < steps; i++ {
		val := &graph.Value{Kind: "id", Name: "v"}
		b.write(syntax.Node{}, cur, "k", val)
		next := b.now.env.get(holder)
		if next == nil || next == cur {
			t.Fatalf("step %d: expected b.write to renew collection value", i)
		}
		if len(b.storedBy[next]) != 0 {
			t.Fatalf("step %d: renewed storedBy copied %d entries, want O(1) storedPrev link", i, len(b.storedBy[next]))
		}
		if b.storedPrev[next] != cur {
			t.Fatalf("step %d: storedPrev[%p] = %p, want %p", i, next, b.storedPrev[next], cur)
		}
		cur = next
	}
	if b.stored[first] {
		t.Fatalf("original object was falsely marked in stored[]")
	}
	if len(b.storedBy[first]) != 1 || b.storedBy[first][0] != target {
		t.Fatalf("original alias storedBy mutated: %+v", b.storedBy[first])
	}
	reached := spread{&b.state}.inside([]*graph.Value{cur})
	var foundTarget, foundUnrelated bool
	for _, v := range reached {
		if v == target {
			foundTarget = true
		}
		if v == unrelated {
			foundUnrelated = true
		}
	}
	if !foundTarget {
		t.Fatalf("inside() did not reach target through %d real b.write renewals", steps)
	}
	if foundUnrelated {
		t.Fatalf("inside() leaked overwritten historical byObject field from prior revision")
	}
	aliasReached := spread{&b.state}.inside([]*graph.Value{first})
	aliasFound := false
	for _, v := range aliasReached {
		if v == target {
			aliasFound = true
			break
		}
	}
	if !aliasFound {
		t.Fatalf("original alias lost reachability to target")
	}
}

func TestSparseStoredPrevChainChargesBudgetAndIsolatesBranches(t *testing.T) {
	t.Parallel()
	const steps = 100
	const midStep = 50

	buildChain := func() (binder, *graph.Value, *graph.Value, *graph.Value, *graph.Value, *graph.Value, *graph.Value) {
		w, _ := newWalk()
		w.rules = &language.Rules{}
		w.knowledge.maker = w.maker
		w.reached = map[string]bool{}
		b := binder{walker: &walker{state: *w}}
		midTarget := &graph.Value{Kind: "id", Name: "midTarget"}
		sibTarget := &graph.Value{Kind: "id", Name: "sibTarget"}
		first := &graph.Value{Kind: collectionKind}
		b.about[first] = about{storage: recordStorage, sized: &extents{0, 0}}
		holder := b.slot(slot{name: resolve.Binding{Name: "box"}})
		b.set(holder, first)

		cur := first
		var midNode *graph.Value
		for i := 0; i < steps; i++ {
			if i == midStep {
				b.rememberStored(cur, midTarget)
				midNode = cur
			}
			b.write(syntax.Node{}, cur, "k", &graph.Value{Kind: "id", Name: "v"})
			cur = b.now.env.get(holder)
		}
		sibling := &graph.Value{Kind: collectionKind}
		b.storedPrev[sibling] = midNode
		b.storedBy[sibling] = append(b.storedBy[sibling], sibTarget)
		return b, first, midNode, cur, sibling, midTarget, sibTarget
	}

	contains := func(vs []*graph.Value, want *graph.Value) bool {
		for _, v := range vs {
			if v == want {
				return true
			}
		}
		return false
	}

	t.Run("exact budget completes full sparse chain and preserves intermediate and sibling isolation", func(t *testing.T) {
		t.Parallel()
		b, first, _, cur, sibling, midTarget, sibTarget := buildChain()
		workBefore := b.cost.Work
		// Exact budget for all storedPrev link hops (steps - midStep = 50 links from cur to midNode).
		b.ways.budget = workBefore + (steps - midStep)
		held := b.heldBy(cur)
		if b.cost.Work != workBefore+(steps-midStep) {
			t.Fatalf("work charged = %d, want %d (exact storedPrev link count)", b.cost.Work-workBefore, steps-midStep)
		}
		if b.reached[graph.WorkLimit] || len(b.test.Unknowns) != 0 {
			t.Fatalf("exact budget unexpectedly triggered WorkLimit=%v unknowns=%d", b.reached[graph.WorkLimit], len(b.test.Unknowns))
		}
		if !contains(held, midTarget) || contains(held, sibTarget) {
			t.Fatalf("heldBy(cur) mid=%v sib=%v, want mid=true sib=false", contains(held, midTarget), contains(held, sibTarget))
		}
		b.ways.budget = 0
		if contains(b.heldBy(first), midTarget) {
			t.Fatalf("older alias first must not observe future midTarget")
		}
		sibHeld := b.heldBy(sibling)
		if !contains(sibHeld, midTarget) || !contains(sibHeld, sibTarget) {
			t.Fatalf("sibling branch mid=%v sib=%v, want both true", contains(sibHeld, midTarget), contains(sibHeld, sibTarget))
		}
	})

	t.Run("budget cutoff stops traversal early and records WorkLimit and unknown", func(t *testing.T) {
		t.Parallel()
		b, _, _, cur, _, midTarget, _ := buildChain()
		workBefore := b.cost.Work
		b.ways.budget = workBefore + 10
		held := b.heldBy(cur)
		if !b.reached[graph.WorkLimit] {
			t.Fatalf("expected WorkLimit to be recorded on budget cutoff")
		}
		if len(b.test.Unknowns) == 0 {
			t.Fatalf("expected declaration-level unknown to be recorded on WorkLimit cutoff")
		}
		if b.cost.Work != workBefore+11 {
			t.Fatalf("expected traversal to stop immediately at budget+1 (%d), got work=%d", workBefore+11, b.cost.Work)
		}
		if contains(held, midTarget) {
			t.Fatalf("cutoff traversal unexpectedly reached midTarget past budget")
		}
	})

	t.Run("production caller path enforces WorkLimit and unknown on sparse chain", func(t *testing.T) {
		t.Parallel()
		b, _, _, cur, _, _, _ := buildChain()
		b.ways.budget = b.cost.Work + 10
		spread{&b.state}.mutation().loseHeld(cur, &graph.Value{Kind: "call"}, true)
		if !b.reached[graph.WorkLimit] || len(b.test.Unknowns) == 0 {
			t.Fatalf("loseHeld did not record WorkLimit/unknown on sparse chain cutoff: limit=%v unknowns=%d", b.reached[graph.WorkLimit], len(b.test.Unknowns))
		}
	})
}
