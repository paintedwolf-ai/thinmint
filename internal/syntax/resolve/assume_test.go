package resolve

import (
	"fmt"
	"slices"
	"testing"
)

func TestAlsoPreservesOrderDedupAndNonAliasing(t *testing.T) {
	a := Assumption{Reason: PathNamesPackage, Name: "a"}
	b := Assumption{Reason: DirectorySearched, Name: "b"}
	c := Assumption{Reason: CodeRan, Name: "c"}
	d := Assumption{Reason: TypeLacks, Name: "d"}

	// Spare capacity in caller slice must not be mutated by also.
	backing := make([]Assumption, 2, 8)
	backing[0], backing[1] = a, b
	sibling := backing[:3]
	sibling[2] = d

	got := also(backing, []Assumption{b, c, a, c})
	want := []Assumption{a, b, c}
	if !slices.Equal(got, want) {
		t.Fatalf("small also: got %v, want %v", got, want)
	}
	if sibling[2] != d {
		t.Fatalf("small also mutated caller spare capacity: got %v, want %v", sibling[2], d)
	}

	// Same check across the map-backed threshold (> linearDedupLimit).
	big := make([]Assumption, 20, 40)
	for i := range big {
		big[i] = Assumption{Reason: SetsElsewhere, Name: fmt.Sprintf("x%d", i)}
	}
	bigSibling := big[:21]
	bigSibling[20] = d

	more := []Assumption{big[0], c, big[19], d, c}
	gotBig := also(big, more)
	wantBig := append(slices.Clone(big), c, d)
	if !slices.Equal(gotBig, wantBig) {
		t.Fatalf("large also: got len %d, want len %d", len(gotBig), len(wantBig))
	}
	if bigSibling[20] != d {
		t.Fatalf("large also mutated caller spare capacity: got %v, want %v", bigSibling[20], d)
	}

	// All duplicates: returns original slice unchanged.
	unchanged := also(big, []Assumption{big[3], big[7]})
	if &unchanged[0] != &big[0] || len(unchanged) != len(big) {
		t.Fatalf("duplicate-only also reallocated unexpectedly")
	}
}

func TestAskerNoteAndAsideLinearScaling(t *testing.T) {
	q := &asker{}
	const n = 2000
	items := make([]Assumption, n)
	for i := range items {
		items[i] = Assumption{Reason: SetsElsewhere, Name: fmt.Sprintf("v%d", i)}
	}

	// Repeated single-item notes must not reallocate O(n^2) times.
	allocs := testing.AllocsPerRun(1, func() {
		q.relied, q.reliedSeen = nil, nil
		for i := range n {
			q.note(items[i : i+1])
			q.note(items[i : i+1]) // duplicate
		}
	})
	if len(q.relied) != n {
		t.Fatalf("got %d assumptions, want %d", len(q.relied), n)
	}
	for i, a := range q.relied {
		if a != items[i] {
			t.Fatalf("order mismatch at %d: got %v, want %v", i, a, items[i])
		}
	}
	// Linear growth + map growth is well under 200 allocations; quadratic Clip was ~2000+.
	if allocs > 300 {
		t.Fatalf("asker.note scaled superlinearly: %.0f allocs for %d items", allocs, n)
	}

	// aside must isolate inner notes from outer relied/reliedSeen.
	extra := Assumption{Reason: CodeRan, Name: "inner"}
	aside(q, func() int {
		q.note([]Assumption{extra})
		return 0
	})
	if len(q.relied) != n || slices.Contains(q.relied, extra) {
		t.Fatalf("aside leaked inner assumption into outer relied")
	}
	q.note([]Assumption{extra})
	if len(q.relied) != n+1 || q.relied[n] != extra {
		t.Fatalf("outer note after aside failed to record %v", extra)
	}
}

func TestAlsoLinearAllocs(t *testing.T) {
	const n = 1000
	base := make([]Assumption, n)
	more := make([]Assumption, n)
	for i := range n {
		base[i] = Assumption{Reason: PathNamesPackage, Name: fmt.Sprintf("a%d", i)}
		more[i] = Assumption{Reason: DirectorySearched, Name: fmt.Sprintf("b%d", i)}
	}
	var merged []Assumption
	allocs := testing.AllocsPerRun(1, func() {
		merged = also(base, more)
	})
	if len(merged) != 2*n {
		t.Fatalf("got %d assumptions, want %d", len(merged), 2*n)
	}
	// One pre-sized slice + one map (<= ~20 allocs); previous Clip-in-loop was 1000+ allocs.
	if allocs > 100 {
		t.Fatalf("also allocated too much for %d+%d merge: %.0f allocs", n, n, allocs)
	}
}
