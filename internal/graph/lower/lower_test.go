package lower

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// broken fails on one name, as a defect in the resolver would.
type broken struct{ written }

func (b broken) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Name && n.Name() == "bad" {
		panic("no such scope")
	}
	return b.written.Identity(n)
}

// A test that cannot be read is an error that names the file. The test stays and
// says that it was not read, and the others are not affected.
func TestPanicLosesOneTest(t *testing.T) {
	for _, surface := range []string{"py", "js"} {
		for name, fails := range map[string]bool{"a": false, "bad": true} {
			tree := st.File(t, st.Surface(t, surface), "suite", st.Func("test", on("check", name)), st.Func("other", on("check", "a")))
			l := with(broken{written{tree.Root()}})
			var found []*lifecycle.Test
			for _, fn := range tree.Root().All(syntax.PartItems) {
				found = append(found, &lifecycle.Test{Name: fn.Name(), Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}})
			}
			tests, err := l.tests(found, tree.Path())
			if fails != (err != nil) || len(tests) != 2 {
				t.Fatalf("%s: %s gave %d tests and %v", surface, name, len(tests), err)
			}
			if tests[0].ParseLoss() != fails || tests[0].Incomplete() != fails || tests[1].ParseLoss() || len(tests[1].Values) == 0 {
				t.Errorf("%s: %s: the test that failed is lost %v, and the other %v", surface, name, tests[0].ParseLoss(), tests[1].ParseLoss())
			}
			if fails && !strings.Contains(err.Error(), tree.Path()) {
				t.Errorf("%s: the error does not name the file: %v", surface, err)
			}
		}
	}
}

// Rows of a test are left out once earlier rows exhaust the declaration's
// aggregate work allowance, and each left-out row says so.
func TestRowsAfterTheBound(t *testing.T) {
	const head = "import pytest\n\ndef check(n):\n    for i in range(3):\n        assert n.x\n        assert n.y\n        assert n.z\n\n"
	text := head + "@pytest.mark.parametrize('n', [1, 2, 3, 4, 5])\ndef test_a(n):\n    check(make(n))\n\n" +
		"@pytest.mark.parametrize('n', [1, 2])\ndef test_b(n):\n" + strings.Repeat("    check(make(n))\n", 20)
	read := func(rowBudget, declBudget int) []*graph.Test {
		surface, _ := language.ForPath("test_a.py")
		tree, err := syntax.Parse("test_a.py", surface, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		l.budget = rowBudget
		l.declBudget = declBudget
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}
	all := read(maxWork, maxDeclWork)
	if len(all) != 7 {
		t.Fatalf("%d tests, not 7", len(all))
	}
	mid := (all[0].Cost.Work + all[6].Cost.Work) / 2
	for name, c := range map[string]struct {
		rowBudget, declBudget, unread, limited int
	}{
		"every row":           {all[0].Cost.Work - 1, 3 * (all[0].Cost.Work - 1), 2, 7},
		"no row":              {maxWork, maxDeclWork, 0, 0},
		"rows that cost less": {mid, 3 * mid, 0, 2},
	} {
		unread, limited := 0, 0
		got := read(c.rowBudget, c.declBudget)
		if len(got) != len(all) {
			t.Fatalf("%s: got %d tests, want %d", name, len(got), len(all))
		}
		for i, x := range got {
			if x.Name != all[i].Name {
				t.Errorf("%s: %s stands where %s was", name, x.Name, all[i].Name)
			}
			if x.Cost.Unread {
				unread++
			}
			if slices.Contains(x.Cost.Limits, workLimit) {
				limited++
				if !x.Incomplete() || !slices.Contains(x.Reasons, workLimit) {
					t.Errorf("%s: %s does not say that it reached the bound", name, x.Name)
				}
			}
		}
		if unread != c.unread || limited != c.limited {
			t.Errorf("%s: %d rows are not read and %d reached the bound, not %d and %d", name, unread, limited, c.unread, c.limited)
		}
	}
}

// Late dependency fan-out on recorded double calls, last-step overshoot at
// finalization, and subtests reaching the work budget each record the named
// work limit and mark the test incomplete.
func TestWorkBoundCoversLateEdgesOvershootAndSubtests(t *testing.T) {
	read := func(path, text string, budget int) []*graph.Test {
		t.Helper()
		surface, _ := language.ForPath(path)
		tree, err := syntax.Parse(path, surface, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		l.budget = budget
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	t.Run("last-step overshoot records work limit", func(t *testing.T) {
		const text = "def test_a():\n    x = 1\n    assert x == 1\n"
		full := read("test_a.py", text, maxWork)
		if len(full) != 1 || full[0].Cost.Work <= 1 {
			t.Fatalf("unexpected baseline: %+v", full)
		}
		// Set budget strictly below final Work so the final step overshoots
		// without another AST node following it.
		limited := read("test_a.py", text, full[0].Cost.Work-1)
		if len(limited) != 1 {
			t.Fatalf("got %d tests, want 1", len(limited))
		}
		got := limited[0]
		if !slices.Contains(got.Cost.Limits, workLimit) || !got.Incomplete() || !slices.Contains(got.Reasons, workLimit) {
			t.Errorf("last-step overshoot not recorded: cost=%+v incomplete=%v reasons=%v", got.Cost, got.Incomplete(), got.Reasons)
		}
	})

	t.Run("recorded call fan-out charges late deps and stops at budget", func(t *testing.T) {
		const calls, reads = 40, 10
		// Hold AST shape, call count, and check count constant; vary only whether
		// the 40 calls reach the observed double m (400 late deps vs 0 late deps).
		shape := func(callee string) string {
			return "from unittest.mock import Mock\n\ndef test_a():\n    m = Mock()\n    other = Mock()\n" +
				strings.Repeat("    "+callee+".send(1)\n", calls) +
				strings.Repeat("    assert m.call_count == 40\n", reads)
		}
		control := read("test_a.py", shape("other"), maxWork)[0]
		fanout := read("test_a.py", shape("m"), maxWork)[0]
		if len(fanout.Values) != len(control.Values) {
			t.Fatalf("shape mismatch: fanout values=%d, control values=%d", len(fanout.Values), len(control.Values))
		}
		if diff := fanout.Cost.Work - control.Cost.Work; diff < calls*reads {
			t.Errorf("late dep charge diff = %d, want >= %d (control=%d, fanout=%d)", diff, calls*reads, control.Cost.Work, fanout.Cost.Work)
		}
		// At budget == control.Cost.Work, the control completes without hitting
		// workLimit while the identical-shape fan-out hits workLimit.
		controlAtBudget := read("test_a.py", shape("other"), control.Cost.Work)[0]
		if slices.Contains(controlAtBudget.Cost.Limits, workLimit) {
			t.Errorf("control unexpectedly hit work limit at its own cost: %+v", controlAtBudget.Cost)
		}
		fanoutAtBudget := read("test_a.py", shape("m"), control.Cost.Work)[0]
		if !slices.Contains(fanoutAtBudget.Cost.Limits, workLimit) || !fanoutAtBudget.Incomplete() {
			t.Errorf("fan-out bypassed work limit at control budget: cost=%+v incomplete=%v", fanoutAtBudget.Cost, fanoutAtBudget.Incomplete())
		}
	})

	t.Run("subtest work limit propagates to parent and subtest", func(t *testing.T) {
		text := "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" +
			"\tt.Run(\"one\", func(t *testing.T) {\n" +
			strings.Repeat("\t\tif open() != 1 {\n\t\t\tt.Fatal()\n\t\t}\n", 15) +
			"\t})\n}\n"
		full := read("a_test.go", text, maxWork)
		if len(full) != 2 {
			t.Fatalf("got %d tests, want 2", len(full))
		}
		bounded := read("a_test.go", text, full[0].Cost.Work/2)
		if len(bounded) != 2 {
			t.Fatalf("bounded run got %d tests, want 2 (parent and subtest)", len(bounded))
		}
		for _, x := range bounded {
			if !slices.Contains(x.Cost.Limits, workLimit) || !x.Incomplete() {
				t.Errorf("test %s missing work limit: cost=%+v incomplete=%v", x.Name, x.Cost, x.Incomplete())
			}
		}
	})
}

// A parameterized declaration whose rows each finish below the per-row work
// budget is still bounded by the per-declaration aggregate allowance, while
// cheap rows complete and the next declaration gets a fresh allowance.
func TestDeclarationAggregateWorkAllowance(t *testing.T) {
	const text = "import pytest\n\n" +
		"@pytest.mark.parametrize('n', [1, 2, 3, 4, 5, 6])\n" +
		"def test_first(n):\n" +
		"    a = n + 1\n" +
		"    b = a + 2\n" +
		"    c = b + 3\n" +
		"    assert c > 0\n\n" +
		"@pytest.mark.parametrize('n', [1, 2, 3])\n" +
		"def test_second(n):\n" +
		"    a = n + 1\n" +
		"    b = a + 2\n" +
		"    c = b + 3\n" +
		"    assert c > 0\n"

	read := func(rowBudget, declBudget int) []*graph.Test {
		t.Helper()
		surface, _ := language.ForPath("test_agg.py")
		tree, err := syntax.Parse("test_agg.py", surface, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		l.budget = rowBudget
		l.declBudget = declBudget
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	baseline := read(maxWork, maxDeclWork)
	if len(baseline) != 9 {
		t.Fatalf("got %d tests, want 9", len(baseline))
	}
	rowWork := baseline[0].Cost.Work
	if rowWork <= 0 {
		t.Fatalf("expected non-zero per-row work, got %d", rowWork)
	}
	for i, x := range baseline {
		if x.Cost.Work != rowWork || x.Incomplete() || x.Cost.Unread {
			t.Fatalf("baseline[%d] (%s): work=%d want %d incomplete=%v unread=%v", i, x.Name, x.Cost.Work, rowWork, x.Incomplete(), x.Cost.Unread)
		}
	}

	t.Run("rows just below per-row budget stop at declaration allowance and next declaration resets", func(t *testing.T) {
		got := read(rowWork+1, 3*rowWork)
		if len(got) != 9 {
			t.Fatalf("got %d tests, want 9", len(got))
		}
		for i := range 3 {
			x := got[i]
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, workLimit) || x.Cost.Work != rowWork {
				t.Errorf("test_first row %d should complete: cost=%+v incomplete=%v", i, x.Cost, x.Incomplete())
			}
		}
		for i := 3; i < 6; i++ {
			x := got[i]
			if !x.Cost.Unread || x.Cost.Work != 0 || !x.Incomplete() || !slices.Contains(x.Cost.Limits, workLimit) || !slices.Contains(x.Reasons, workLimit) {
				t.Errorf("test_first row %d should be unread at work limit: cost=%+v incomplete=%v reasons=%v", i, x.Cost, x.Incomplete(), x.Reasons)
			}
		}
		for i := 6; i < 9; i++ {
			x := got[i]
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, workLimit) || x.Cost.Work != rowWork {
				t.Errorf("test_second row %d should get fresh allowance: cost=%+v incomplete=%v", i-6, x.Cost, x.Incomplete())
			}
		}
	})

	t.Run("remaining declaration allowance tightens boundary row before unread", func(t *testing.T) {
		got := read(rowWork+1, 2*rowWork+rowWork/2)
		if len(got) != 9 {
			t.Fatalf("got %d tests, want 9", len(got))
		}
		for i := range 2 {
			if got[i].Incomplete() || got[i].Cost.Unread {
				t.Errorf("row %d should complete: cost=%+v incomplete=%v", i, got[i].Cost, got[i].Incomplete())
			}
		}
		boundary := got[2]
		if boundary.Cost.Unread || boundary.Cost.Work <= 0 || !boundary.Incomplete() || !slices.Contains(boundary.Cost.Limits, workLimit) || !slices.Contains(boundary.Reasons, workLimit) {
			t.Errorf("boundary row should hit work limit mid-row: cost=%+v incomplete=%v reasons=%v", boundary.Cost, boundary.Incomplete(), boundary.Reasons)
		}
		for i := 3; i < 6; i++ {
			if !got[i].Cost.Unread || got[i].Cost.Work != 0 || !slices.Contains(got[i].Cost.Limits, workLimit) {
				t.Errorf("row %d after boundary should be unread: cost=%+v", i, got[i].Cost)
			}
		}
	})

	t.Run("cheap rows within declaration allowance all complete", func(t *testing.T) {
		got := read(rowWork+1, 6*rowWork)
		if len(got) != len(baseline) {
			t.Fatalf("got %d tests, want %d", len(got), len(baseline))
		}
		for i, x := range got {
			if x.Name != baseline[i].Name {
				t.Errorf("control[%d]: got %s, want %s", i, x.Name, baseline[i].Name)
			}
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, workLimit) {
				t.Errorf("control[%d] (%s) unexpectedly limited: cost=%+v incomplete=%v", i, x.Name, x.Cost, x.Incomplete())
			}
		}
	})
}

func TestLoweredUnknownsAreSettledAndRaceFree(t *testing.T) {
	src := `package demo

import "testing"

func TestParent(t *testing.T) {
	a := unknownA(1)
	b := unknownB(a)
	t.Run("sub1", func(t *testing.T) {
		c := unknownC(b)
		if c != 1 {
			t.Fatal("bad")
		}
	})
	t.Run("sub2", func(t *testing.T) {
		d := unknownD(a)
		if d != 2 {
			t.Fatal("bad")
		}
	})
	if b != 3 {
		t.Fatal("bad")
	}
}
`
	surface, _ := language.ForPath("demo_test.go")
	tree, err := syntax.Parse("demo_test.go", surface, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	set := frameworks.Builtin()
	tests, _, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).File(tree)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 3 {
		t.Fatalf("expected parent + 2 subtests, got %d", len(tests))
	}

	// Verify no *graph.Unknown pointer is shared across lowered tests.
	seen := map[*graph.Unknown]*graph.Test{}
	for _, gt := range tests {
		if len(gt.Unknowns) == 0 {
			t.Fatalf("%s: expected unknowns from unresolved calls", gt.Name)
		}
		for _, u := range gt.Unknowns {
			if prev := seen[u]; prev != nil {
				t.Fatalf("unknown %p shared between %s and %s", u, prev.Name, gt.Name)
			}
			seen[u] = gt
		}
	}

	// Verify exact behavioral equivalence between settled lowered tests and an unsettled copy.
	for _, gt := range tests {
		unsettled := &graph.Test{Name: gt.Name}
		for _, u := range gt.Unknowns {
			unsettled.Unknowns = append(unsettled.Unknowns, &graph.Unknown{
				Reason:     u.Reason,
				Site:       u.Site,
				Extent:     u.Extent,
				Call:       u.Call,
				Reach:      u.Reach,
				MayCheck:   u.MayCheck,
				MayExit:    u.MayExit,
				Jumps:      u.Jumps,
				MayReplace: u.MayReplace,
				OfPath:     u.OfPath,
			})
		}
		for _, v := range gt.Values {
			gotTouch := gt.Touched(v)
			wantTouch := unsettled.Touched(v)
			gotR, gotU := gotTouch.Any()
			wantR, wantU := wantTouch.Any()
			if gotR != wantR || gotU != wantU {
				t.Fatalf("%s value %q: settled=(%v,%v) want=(%v,%v)", gt.Name, v.Raw, gotR, gotU, wantR, wantU)
			}
			for i, u := range gt.Unknowns {
				r1, u1, b1 := u.ReachesDetail(v)
				r2, u2, b2 := unsettled.Unknowns[i].ReachesDetail(v)
				if r1 != r2 || u1 != u2 || b1 != b2 {
					t.Fatalf("%s unknown %d value %q: settled=(%v,%v,%v) want=(%v,%v,%v)", gt.Name, i, v.Raw, r1, u1, b1, r2, u2, b2)
				}
			}
		}
	}

	// Verify concurrent reach queries across parent and subtests are race-free.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, gt := range tests {
				for _, v := range gt.Values {
					_, _ = gt.ReachedState(v)
					for _, u := range gt.Unknowns {
						_, _, _ = u.ReachesDetail(v)
					}
				}
			}
		}()
	}
	wg.Wait()
}
