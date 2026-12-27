package lower

import (
	"slices"
	"testing"
)

// referenceHistory reads small histories as ordered lists. A join retains
// every occurrence on the first path whose identity is also on the second.
func referenceHistory(e, after *event) told {
	if e == after {
		return told{}
	}
	if two, ok := e.what.(either); ok {
		a, b := referenceHistory(two[0], after), referenceHistory(two[1], after)
		out := told{open: a.open || b.open}
		for _, x := range a.events {
			if slices.Contains(b.events, x) {
				out.events = append(out.events, x)
			} else {
				out.open = true
			}
		}
		for _, x := range b.events {
			if !slices.Contains(a.events, x) {
				out.open = true
			}
		}
		return out
	}
	out := referenceHistory(e.before, after)
	if _, ok := e.what.(more); ok {
		out.open = true
	} else {
		out.events = append(out.events, e.what)
	}
	return out
}

func TestHistoryIntersections(t *testing.T) {
	start := (*event)(nil).then("start")
	for _, n := range []int{0, 1, 63, 64, 65, 129} {
		common := start
		for i := range n {
			common = common.then(i)
		}
		first := common.then("x").then("y").then("x")
		second := common.then("y").then("x")
		agree := first.or(second)
		differ := first.or(common.then("z"))
		for _, root := range []*event{
			first, common.then(more{}).or(common.then(more{})), agree, differ, agree.or(differ).then("end"),
			first.or(common), first.or(common.then(more{})),
			agree.then("a").or(agree.then("b")).then("b"),
			first.or(second).or(second.or(first)),
		} {
			for _, after := range []*event{nil, start} {
				want := referenceHistory(root, after)
				var h histories
				got := h.of(root, after)
				if h.full || want.open != got.open || !slices.Equal(got.events, want.events) {
					t.Fatalf("%d shared events: got %+v, want %+v", n, got, want)
				}
			}
		}
	}
}

func TestHistoryWideFrontier(t *testing.T) {
	// The same siblings feed two different joins. They must stay live until
	// both have consumed them. Full-width rows exceed the scratch budget.
	const prefix, siblings = 16384, 8192
	var root *event
	for i := range prefix {
		root = root.then(i)
	}
	arms := make([]*event, siblings)
	for i := range arms {
		arms[i] = root.then("shared")
	}
	left, right := arms[0], arms[siblings-1]
	for i := 1; i < siblings; i++ {
		left = left.or(arms[i])
		right = right.or(arms[siblings-1-i])
	}
	for _, tc := range []struct {
		last string
		open bool
	}{
		{"last", false}, {"different", true},
	} {
		var h histories
		got := h.of(left.then("last").or(right.then(tc.last)), nil)
		if h.full || got.open != tc.open || len(got.events) < prefix+1 || got.events[prefix] != "shared" {
			t.Fatalf("lost shared evidence: full=%t, open=%t, events=%d", h.full, got.open, len(got.events))
		}
		for i := range prefix {
			if got.events[i] != i {
				t.Fatalf("event %d = %v", i, got.events[i])
			}
		}
		if (tc.open && len(got.events) != prefix+1) || (!tc.open && !slices.Equal(got.events[prefix+1:], []any{"last"})) {
			t.Fatalf("last events %v", got.events[prefix+1:])
		}
	}
}

func TestHistoryStorageTracksLiveBranches(t *testing.T) {
	// A linear prefix needs only one row. A late fork needs space for
	// both inputs until the join, independent of how long the prefix is.
	for _, n := range []int{32, 4096} {
		var order []*event
		var prefix *event
		for i := range n {
			prefix = prefix.then(i)
			order = append(order, prefix)
		}
		if _, slots := historyLayout(order); slots != 1 {
			t.Fatalf("%d straight events need %d rows", n, slots)
		}
		a, b := prefix.then("a"), prefix.then("b")
		order = append(order, a, b, a.or(b))
		rows, slots := historyLayout(order)
		if slots != 2 || rows[n+1].slot == rows[n+2].slot {
			t.Fatalf("%d events then one fork: %d rows, inputs at %d and %d", n, slots, rows[n+1].slot, rows[n+2].slot)
		}
	}
}
