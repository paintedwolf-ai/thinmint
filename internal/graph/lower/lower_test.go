package lower

import (
	"slices"
	"strings"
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

// Rows of a test are left out only once three of them have reached the bound on
// the work, and each of those says so.
func TestRowsAfterTheBound(t *testing.T) {
	const head = "import pytest\n\ndef check(n):\n    for i in range(3):\n        assert n.x\n        assert n.y\n        assert n.z\n\n"
	for name, c := range map[string]struct {
		most, unread, limited int
	}{
		"every row":           {1, 2, 7},
		"no row":              {maxWork, 0, 0},
		"rows that cost less": {0, 0, 2},
	} {
		text := head + "@pytest.mark.parametrize('n', [1, 2, 3, 4, 5])\ndef test_a(n):\n    check(make(n))\n\n" +
			"@pytest.mark.parametrize('n', [1, 2])\ndef test_b(n):\n" + strings.Repeat("    check(make(n))\n", 20)
		read := func(most int) []*graph.Test {
			surface, _ := language.ForPath("test_a.py")
			tree, err := syntax.Parse("test_a.py", surface, []byte(text))
			if err != nil {
				t.Fatal(err)
			}
			set := frameworks.Builtin()
			l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			l.budget = most
			tests, _, err := l.File(tree)
			if err != nil {
				t.Fatal(err)
			}
			return tests
		}
		all := read(maxWork)
		if len(all) != 7 {
			t.Fatalf("%d tests, not 7", len(all))
		}
		most := c.most
		if most == 0 { // between the cheap rows and the dear ones
			most = (all[0].Cost.Work + all[6].Cost.Work) / 2
		}
		unread, limited := 0, 0
		for i, x := range read(most) {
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
