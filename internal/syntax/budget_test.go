package syntax

import (
	"errors"
	"math"
	"testing"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func fileBudget(bytes uintptr) *parseBudget {
	return &parseBudget{bytes: bytes, storage: NewStorage(StorageLimit, ArrayLimit)}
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
		if b.reserve(tc.count, 10) != tc.ok || errors.Is(b.stopped, ErrArrayLimit) == tc.ok {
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
		"go": "package p\nvar x = new(1)\n",
		"rs": "fn f() { a!(b!(1, g(2))); }",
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
			c, root, err := opened(s, source)
			if err != nil {
				t.Fatal(err)
			}
			initial := ArrayLimit - c.budget.bytes
			c.budget.storage = NewStorage(StorageLimit, ArrayLimit)
			c.parser.SetParseWorkLimits(ts.ParseWorkLimits{IterationLimit: 1})
			tree, err := c.finish(s, root)
			var stop *ts.ParseStoppedEarlyError
			if tree != nil || !Refused(err) || !errors.As(err, &stop) || stop.Reason != ts.ParseStopIterationLimit {
				t.Fatalf("nested stop gave tree=%t error=%v", tree != nil, err)
			}
			if _, err := c.parse(c.source); !errors.Is(err, stop) {
				t.Fatal("lost first refusal", err)
			}

			full := fileBudget(ArrayLimit)
			want, err := parse(path, s, []byte(source), full)
			if err != nil {
				t.Fatal(err)
			}
			if full.work >= leastWork+workPerByte*len(source)-parseWork-len(source) {
				t.Fatal("no nested read")
			}
			exact := ArrayLimit - full.bytes
			for _, limit := range []uintptr{initial - 1, initial, exact - 1, exact, exact + 1} {
				b := fileBudget(limit)
				tree, err := parse(path, s, []byte(source), b)
				if limit < exact {
					if !errors.Is(err, ErrArrayLimit) || tree != nil || b.stopped != ErrArrayLimit {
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
				b := fileBudget(ArrayLimit)
				tree, err := parse(path, s, src, b)
				if err != nil {
					t.Fatal(err)
				}
				if tree.count() != cap(tree.small.nodes)+cap(tree.large.nodes) || rootEnd(tree) != tree.count() {
					t.Fatalf("%s: inconsistent root extent or node reservation", expr)
				}
				total := ArrayLimit - b.bytes
				n := retainedArrays(tree)
				first, _, err := opened(s, string(src))
				if err != nil {
					t.Fatal(err)
				}
				if total < ArrayLimit-first.budget.bytes+n {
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

func rootEnd(tree *Tree) int {
	if tree.small.nodes != nil {
		return int(tree.small.nodes[0].after)
	}
	return int(tree.large.nodes[0].after)
}

func TestParserStopAndRecoveredSyntax(t *testing.T) {
	t.Parallel()
	s, _ := language.ForPath("a.go")
	c, root, err := opened(s, "package p\nvar x = new(int)\n")
	if err != nil {
		t.Fatal(err)
	}
	c.budget.storage = NewStorage(StorageLimit, ArrayLimit)
	c.parser.SetParseWorkLimits(ts.ParseWorkLimits{IterationLimit: 1})
	if tree, err := c.finish(s, root); err != nil || tree.HasLoss() {
		t.Fatal("an ordinary call needs no retry", err)
	}
	if _, err := c.parse(c.source); !Refused(err) || !errors.Is(err, ts.ErrParseStoppedEarly) {
		t.Fatal("expected direct parser interruption", err)
	}
	tree, err := Parse(c.path, s, []byte("package p\nfunc f() { g(a b) }\n"))
	if err != nil || !tree.HasLoss() {
		t.Fatal("invalid syntax should remain visible as a loss", err)
	}
}
