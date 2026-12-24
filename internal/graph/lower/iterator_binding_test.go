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
