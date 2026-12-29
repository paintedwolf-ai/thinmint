package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestIteratorBinding(t *testing.T) {
	for _, tc := range []struct {
		name, setup, args, options string
		kind                       graph.IteratorKind
	}{
		{"default", "", "", "", graph.IteratorShortest},
		{"permissive", "", "", ", strict=False", graph.IteratorShortest},
		{"strict", "", "", ", strict=True", graph.IteratorStrictZip},
		{"dynamic", "import os", "", ", strict=bool(os.getenv('STRICT'))", graph.IteratorUnknown},
		{"shadowed", "def zip(a,b): return [(0,0)]", "", "", graph.IteratorNone},
		{"imported", "from tools import zip", "", "", graph.IteratorNone},
		{"parameter", "", "zip", "", graph.IteratorNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := lowerFiles(t, map[string]string{
				"tools.py":      "def zip(a,b): return [(0,0)]\n",
				"test_pairs.py": tc.setup + "\ndef test_pairs(" + tc.args + "):\n    for x,y in zip([1,2],[3,4]" + tc.options + "):\n        assert x<y\n",
			}, "test_pairs.py")
			checkIterator(t, gt, tc.kind)
		})
	}
	gt := testOf(t, "go", "for _, p := range zip(1, 2) { if p == 0 { t.Fatal() } }", "func zip(a,b int) []int { return []int{a,b} }")
	checkIterator(t, gt, graph.IteratorNone)
}

func checkIterator(t *testing.T, gt *graph.Test, want graph.IteratorKind) {
	t.Helper()
	if len(gt.Loops) != 1 || len(gt.Loops[0].Checks) != 1 {
		t.Fatalf("expected one loop with a check: %+v", gt.Loops)
	}
	guard := gt.Loops[0].Guard
	if guard == nil || guard.IterKind != want {
		t.Fatalf("want kind %v, got %+v", want, guard)
	}
}

func TestChecksAroundIteration(t *testing.T) {
	const loop = "for got, want in zip(items,[1,2]):\n    assert got==want\n"
	for _, check := range []string{"assert len(items)==2", "assert items==[1,2]"} {
		for _, tc := range []struct {
			name, body string
			live       bool
		}{
			{"before", check + "\n" + loop, true},
			{"after", loop + check, true},
			{"return", loop + "return\n" + check, false},
			{"uninvoked", "def unused():\n    " + check + "\n" + loop, false},
		} {
			t.Run(tc.name+"/"+check, func(t *testing.T) {
				gt := testOf(t, "py", "items=[1,2]\n"+tc.body, "")
				checkIterator(t, gt, graph.IteratorShortest)
				inside := gt.Loops[0].Checks[0]
				if len(gt.Checks) != 2 {
					t.Fatalf("checks: %+v", gt.Checks)
				}
				for _, c := range gt.Checks {
					want := tc.live || c == inside
					if on, known := gt.OnModeledPath(c); !known || on != want || gt.IsIdle(c) == want {
						t.Errorf("line %d: on path=%v known=%v idle=%v, want live=%v", c.Line, on, known, gt.IsIdle(c), want)
					}
				}
			})
		}
	}
}

func TestBorrowedArrayIteration(t *testing.T) {
	for _, tc := range []struct {
		name, signature, setup, body string
		count                        int // negative leaves entry unresolved
	}{
		{"empty", "&[i32]", "", "visit(&[])", 0},
		{"single", "&[i32]", "", "visit(&[1])", 1},
		{"several", "&[i32; 2]", "", "visit(&[1, 2])", 2},
		{"shared literal", "&[i32]", "", "let data = &[1, 2]; visit(data)", 2},
		{"nested reference", "&[&str]", "", `visit(&["a", "b"])`, 2},
		{"rebound", "&[i32]", "items = unknown();", "visit(&[1])", -1},
		{"opaque", "&[i32]", "", "visit(unknown())", -1},
		{"repeat", "&[i32]", "", "visit(&[1; 2])", -1},
		{"conditional", "&[i32]", "", "visit(&[#[cfg(unix)] 1])", -1},
		{"optional attribute", "&[i32]", "", "visit(&[#[cfg_attr(unix, cfg(any()))] 1])", -1},
		{"mutable", "&[i32]", "", "visit(&mut [1, 2])", -1},
		{"raw", "&[i32]", "", "let p = &raw const [1, 2]; unsafe { visit(&*p) }", -1},
		{"changed backing", "&[i32]", "", "let data = &mut [1, 2]; data[0] = 3; visit(data)", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "use external::{unknown, accepts}; fn visit(mut items: " + tc.signature + ") { " + tc.setup +
				" for item in items { assert!(accepts(item)); } } #[test] fn sample() { " + tc.body + " }"
			g := branchTest(t, "rs", "tests/items.rs", src)
			if len(g.Loops) != 1 {
				t.Fatalf("loops %d", len(g.Loops))
			}
			loop := g.Loops[0]
			possible, known := graph.EmptyIteration(loop.Guard)
			if tc.count < 0 {
				if known {
					t.Fatalf("unsupported reference decided empty possibility as %t", possible)
				}
				if len(loop.Checks) != 1 || len(g.Checks) != 1 {
					t.Fatalf("expected loop body check to survive, got loop.Checks=%d g.Checks=%d", len(loop.Checks), len(g.Checks))
				}
				var entered, bypassed bool
				for _, p := range g.Paths {
					if len(p.Visits) != 1 {
						continue
					}
					if p.Visits[0].Iterations > 0 && len(p.Checks) == 1 {
						entered = true
					}
					if p.Visits[0].Iterations == 0 && len(p.Checks) == 0 {
						if !p.Unknown || g.IsPathSuccessful(p) {
							t.Fatalf("uncertain loop bypass must be unknown and not successful: path=%+v", p)
						}
						bypassed = true
					}
				}
				if !entered || !bypassed {
					t.Fatalf("unknown extent must retain both body check (entered=%v) and uncertain bypass (bypassed=%v): paths=%+v",
						entered, bypassed, g.Paths)
				}
				return
			}
			source, repeats := loop.ElementSource()
			if !known || possible != (tc.count == 0) || repeats != (tc.count > 1) || source != loop.Guard {
				t.Fatalf("possible=%t known=%t repeats=%t source=%+v", possible, known, repeats, source)
			}
			if len(g.Paths) != 1 || g.Paths[0].Unknown || len(g.Paths[0].Visits) != 1 {
				t.Fatalf("paths %+v", g.Paths)
			}
			p := g.Paths[0]
			if (p.Visits[0].Iterations == 0) != (tc.count == 0) || len(p.Checks) != min(1, tc.count) {
				t.Fatalf("visit %+v, checks %d", p.Visits[0], len(p.Checks))
			}
		})
	}
}

// The same address can be iterated through different contracts.
func TestBorrowedArrayErasure(t *testing.T) {
	g := branchTest(t, "rs", "tests/erase.rs", `
trait Marker {}
impl Marker for [i32; 2] {}
impl<'a> IntoIterator for &'a dyn Marker {
    type Item = &'a i32;
    type IntoIter = std::iter::Empty<Self::Item>;
    fn into_iter(self) -> Self::IntoIter { std::iter::empty() }
}
fn typed(items: &[i32]) { for x in items { assert!(*x > 0); } }
fn erased(items: &dyn Marker) { for x in items { assert!(*x > 0); } }
#[test] fn inspect() {
    let data = &[1, 2];
    typed(data);
    erased(data);
    typed(data);
}`)
	if len(g.Loops) != 3 {
		t.Fatalf("loops %d", len(g.Loops))
	}
	for i, loop := range g.Loops {
		possible, known := graph.EmptyIteration(loop.Guard)
		if known != (i != 1) || possible {
			t.Errorf("loop %d possible=%t known=%t", i, possible, known)
		}
	}
}
