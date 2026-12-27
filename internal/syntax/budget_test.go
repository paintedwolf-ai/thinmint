package syntax

import (
	"errors"
	"math"
	"testing"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func fileBudget(bytes uintptr) *parseBudget {
	return &parseBudget{bytes: bytes, storage: NewStorage(StorageLimit)}
}

func TestArrayReservations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		room  uintptr
		count uint
		ok    bool
	}{
		{0, 1, false}, {19, 2, false}, {20, 2, true}, {21, 2, true}, {20, ^uint(0), false}, {^uintptr(0), math.MaxInt32 + 1, false},
	} {
		b := parseBudget{bytes: tc.room}
		if b.reserve(tc.count, 10) != tc.ok || b.refused == tc.ok {
			t.Fatalf("reservation %+v gave %+v", tc, b)
		}
		if tc.ok {
			if b.bytes != tc.room-20 {
				t.Fatal("wrong charge", b.bytes)
			}
		} else if b.reserve(0, 10) || b.bytes != tc.room {
			t.Fatal("a refused reservation changed the allowance or allowed a retry")
		}
	}
}

// An escape can recover from a grammar error. It must never recover from a
// refusal, even when the first parse fits and a later interpretation fails.
func TestNestedParseSharesAllowance(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]string{
		"go":  "package p\nvar x = new(1)\n",
		"rs":  "fn f() { a!(b!(1, g(2))); }",
		"cpp": "TEST(Order, Sum) { check(); }\n",
	} {
		t.Run(name, func(t *testing.T) {
			var s *language.Surface
			for _, lang := range language.Surfaces() {
				if lang.Name == name {
					s = lang
					break
				}
			}
			if s == nil {
				t.Fatal(name)
			}
			path := "a" + s.Extensions[0]
			c, _, err := opened(s, source)
			if err != nil {
				t.Fatal(err)
			}
			c.parser.Close()
			initial := arrayLimit - c.budget.bytes
			full := fileBudget(arrayLimit)
			want, err := parse(path, s, []byte(source), full)
			if err != nil {
				t.Fatal(err)
			}
			if full.work >= leastWork+workPerByte*len(source)-parseWork-len(source) {
				t.Fatal("no nested read")
			}
			exact := arrayLimit - full.bytes
			for _, limit := range []uintptr{initial - 1, initial, exact - 1, exact, exact + 1} {
				b := fileBudget(limit)
				tree, err := parse(path, s, []byte(source), b)
				if limit < exact {
					if !errors.Is(err, ErrArrayLimit) || tree != nil || !b.refused {
						t.Errorf("%d of %d bytes gave tree=%t error=%v", limit, exact, tree != nil, err)
					}
				} else if err != nil || b.bytes != limit-exact || outline(tree.Root()) != outline(want.Root()) {
					t.Errorf("fit at %d of %d bytes: %v", limit, exact, err)
				}
			}
		})
	}
}

// The final reservation must cover each backing store, even when parts
// of an expression are opaque or missing.
func TestFinalArraysFitReservation(t *testing.T) {
	t.Parallel()
	for _, s := range language.Surfaces() {
		if mappings[s.Name+".yaml"] == nil {
			continue
		}
		t.Run(s.Name, func(t *testing.T) {
			wrap := around[s.Name]
			for _, expr := range []string{"f(a, g(2), true)", "missing(", "1"} {
				src := []byte(wrap[0] + expr + wrap[1])
				path := "x" + s.Extensions[0]
				b := fileBudget(arrayLimit)
				tree, err := parse(path, s, src, b)
				if err != nil {
					t.Fatal(err)
				}
				if len(tree.nodes) != cap(tree.nodes) || len(tree.edges) != cap(tree.edges) || len(tree.nodes) != len(tree.edges)+1 {
					t.Fatalf("%s: inconsistent node/edge counts", expr)
				}
				total := arrayLimit - b.bytes
				n := uintptr(cap(tree.nodes))*unsafe.Sizeof(record{}) + uintptr(cap(tree.edges))*unsafe.Sizeof(edge{}) + uintptr(cap(tree.attrs))*unsafe.Sizeof(attr{})
				first, _, err := opened(s, string(src))
				if err != nil {
					t.Fatal(err)
				}
				first.parser.Close()
				if total < arrayLimit-first.budget.bytes+n {
					t.Fatalf("%s: tree outgrew its reservation", expr)
				}
				limited := fileBudget(total - 1)
				if got, err := parse(path, s, src, limited); got != nil || !errors.Is(err, ErrArrayLimit) {
					t.Fatalf("%s: one byte short, tree=%t error=%v", expr, got != nil, err)
				}
			}
		})
	}
}
