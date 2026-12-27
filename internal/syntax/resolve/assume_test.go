package resolve

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

func TestAlsoPreservesOrderDedupAndImmutableInputs(t *testing.T) {
	a := Assumption{Reason: PathNamesPackage, Name: "a"}
	b := Assumption{Reason: DirectorySearched, Name: "b"}
	c := Assumption{Reason: CodeRan, Name: "c"}
	d := Assumption{Reason: HolderLacks, Name: "d"}

	// Spare capacity in caller slice must not be mutated by also (small path).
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

	// Same check above linearDedupLimit (map-backed path).
	big := make([]Assumption, 20, 40)
	for i := range big {
		big[i] = Assumption{Reason: SetsElsewhere, Name: fmt.Sprintf("x%d", i)}
	}
	bigSibling := big[:21]
	bigSibling[20] = d

	gotBig := also(big, []Assumption{big[0], c, big[19], d, c})
	wantBig := append(slices.Clone(big), c, d)
	if !slices.Equal(gotBig, wantBig) {
		t.Fatalf("large also: got len %d, want len %d", len(gotBig), len(wantBig))
	}
	if bigSibling[20] != d {
		t.Fatalf("large also mutated caller spare capacity: got %v, want %v", bigSibling[20], d)
	}

	// All duplicates: returns original slice without mutating or reallocating.
	unchanged := also(big, []Assumption{big[3], big[7]})
	if &unchanged[0] != &big[0] || len(unchanged) != len(big) {
		t.Fatalf("duplicate-only also reallocated unexpectedly")
	}
}

func TestAlsoConcurrentNonAliasing(t *testing.T) {
	shared := make([]Assumption, 4, 32)
	for i := range shared {
		shared[i] = Assumption{Reason: PathNamesPackage, Name: fmt.Sprintf("s%d", i)}
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			extra := make([]Assumption, 20)
			for i := range extra {
				extra[i] = Assumption{Reason: DirectorySearched, Name: fmt.Sprintf("g%d_%d", id, i)}
			}
			merged := also(shared, extra)
			if len(merged) != len(shared)+len(extra) {
				t.Errorf("goroutine %d: got len %d, want %d", id, len(merged), len(shared)+len(extra))
			}
		}(g)
	}
	wg.Wait()
}

func TestAssumptionsOrderTruncateAndAside(t *testing.T) {
	var q asker
	const n = 32
	items := make([]Assumption, n)
	for i := range items {
		items[i] = Assumption{Reason: SetsElsewhere, Name: fmt.Sprintf("v%d", i)}
		q.relied.Add(items[i], items[i])
	}
	if !slices.Equal(q.relied.Items(), items) {
		t.Fatalf("Assumptions.Add order/dedup mismatch")
	}

	// Truncate returns an independent suffix and removes it from seen so it can be re-added.
	extra := Assumption{Reason: CodeRan, Name: "suffix"}
	before := q.relied.Len()
	q.relied.Add(extra)
	suffix := q.relied.Truncate(before)
	if !slices.Equal(suffix, []Assumption{extra}) || q.relied.Len() != before {
		t.Fatalf("Truncate returned %v, len %d", suffix, q.relied.Len())
	}
	other := Assumption{Reason: HolderLacks, Name: "other"}
	q.relied.Add(other)
	if suffix[0] != extra {
		t.Fatalf("appending after Truncate aliased returned suffix")
	}
	q.relied.Add(extra)
	if q.relied.Len() != before+2 || q.relied.Items()[before+1] != extra {
		t.Fatalf("re-adding truncated assumption failed: seen map was stale")
	}

	// aside isolates inner notes from outer relied.
	inner := Assumption{Reason: CodeRan, Name: "inner"}
	beforeAside := q.relied.Len()
	aside(&q, func() int {
		q.relied.Add(inner)
		return 0
	})
	if q.relied.Len() != beforeAside || slices.Contains(q.relied.Items(), inner) {
		t.Fatalf("aside leaked inner assumption into outer relied")
	}
}

func BenchmarkAlso(b *testing.B) {
	for _, n := range []int{16, 256, 2048} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			base := make([]Assumption, n)
			more := make([]Assumption, n)
			for i := range n {
				base[i] = Assumption{Reason: PathNamesPackage, Name: fmt.Sprintf("a%d", i)}
				more[i] = Assumption{Reason: DirectorySearched, Name: fmt.Sprintf("b%d", i)}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_ = also(base, more)
			}
		})
	}
}

func BenchmarkAssumptionsAdd(b *testing.B) {
	for _, n := range []int{16, 256, 2048} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			items := make([]Assumption, n)
			for i := range n {
				items[i] = Assumption{Reason: SetsElsewhere, Name: fmt.Sprintf("v%d", i)}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var s Assumptions
				for i := range n {
					s.Add(items[i])
					s.Add(items[i])
				}
			}
		})
	}
}
