package lower

import (
	"errors"
	"fmt"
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

const brokenScope = "no such scope"

// broken fails on one name, as a defect in the resolver would.
type broken struct{ written }

func (b broken) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Name && n.Name() == "bad" {
		panic(brokenScope)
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
			tests, err := l.blocks(found, tree.Path(), graph.FileLimit, nil)
			if fails != (err != nil) || len(tests) != 2 {
				t.Fatalf("%s: %s gave %d tests and %v", surface, name, len(tests), err)
			}
			first, other := tests[0], tests[1]
			if first.Failed() != fails || first.Unread() != fails || first.Incomplete() != fails || first.ParseLoss() {
				t.Errorf("%s: %s: failed %v, unread %v, incomplete %v, parse loss %v", surface, name, first.Failed(), first.Unread(), first.Incomplete(), first.ParseLoss())
			}
			if other.Unread() || len(other.Values) == 0 {
				t.Errorf("%s: %s: sibling unread %v, values %d", surface, name, other.Unread(), len(other.Values))
			}
			if !fails {
				continue
			}
			if !strings.Contains(err.Error(), tree.Path()) || !strings.Contains(err.Error(), brokenScope) {
				t.Errorf("%s: error missing file or cause: %v", surface, err)
			}
			if !slices.ContainsFunc(first.Reasons, func(reason string) bool { return strings.Contains(reason, brokenScope) }) {
				t.Errorf("%s: missing cause in %v", surface, first.Reasons)
			}
			if got, err := l.blocks(found[:1], tree.Path(), 1, nil); got != nil || !errors.Is(err, graph.ErrFileLimit) {
				t.Errorf("%s: unaffordable placeholder returned %v, %v", surface, got, err)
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
		tests, _, err := l.File(tree, graph.FileLimit)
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
			if slices.Contains(x.Cost.Limits, graph.WorkLimit) {
				limited++
				if !x.Incomplete() || !slices.Contains(x.Reasons, graph.WorkLimit) {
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
		tests, _, err := l.File(tree, graph.FileLimit)
		if err != nil {
			t.Fatal(err)
		}
		return tests
	}

	t.Run("a partial join cannot prove a live check idle", func(t *testing.T) {
		for path, source := range map[string]string{
			"test_items.py": "def test_items():\n    if early():\n        return\n    assert seen() == 1\n    if branch():\n        x = 1\n" +
				strings.Repeat("        x += 2\n", 60) + "    assert final() == 2\n",
			"items_test.go": "package p\nimport \"testing\"\nfunc TestItems(t *testing.T){\nif early(){return}\nif seen()!=1{t.Fatal()}\nif branch(){\nx:=1\n" +
				strings.Repeat("x++\n", 60) + "_ = x\n}\nif final()!=2{t.Fatal()}\n}\n",
		} {
			full := read(path, source, maxWork)[0]
			if len(full.Checks) != 2 {
				t.Fatalf("%s: got %d checks in the full walk", path, len(full.Checks))
			}
			first := full.Checks[0]
			on, known := full.OnModeledPath(first)
			exit, certain := full.AllPathsExitBefore(first)
			if !known || !on || !certain || exit || full.IsIdle(first) {
				t.Errorf("%s: full reach %v/%v, prior exit %v/%v, idle %v", path, on, known, exit, certain, full.IsIdle(first))
			}
			cut := read(path, source, full.Cost.Work/2)[0]
			if len(cut.Checks) != 1 || !slices.Contains(cut.Cost.Limits, graph.WorkLimit) {
				t.Fatalf("%s: got %d checks and limits %v", path, len(cut.Checks), cut.Cost.Limits)
			}
			first = cut.Checks[0]
			on, known = cut.OnModeledPath(first)
			exit, certain = cut.AllPathsExitBefore(first)
			if known || certain || cut.IsIdle(first) {
				t.Errorf("%s: partial reach %v/%v, prior exit %v/%v, idle %v", path, on, known, exit, certain, cut.IsIdle(first))
			}
		}
	})

	t.Run("a skip on the only remaining path is conditional", func(t *testing.T) {
		for _, tc := range []struct{ path, start, condition, skip, end, tail string }{
			{"test_mode.py", "import pytest\ndef test_mode():\n", "    if early():\n    ", "    pytest.skip()\n", "    if active():\n" + strings.Repeat("        work()\n", 40), ""},
			{"mode_test.go", "package p\nimport \"testing\"\nfunc TestMode(t *testing.T){\n", "if early(){", "t.Skip()\n", "}\nif active(){\n" + strings.Repeat("work()\n", 40) + "}\n", "}\n"},
		} {
			always := read(tc.path, tc.start+tc.skip+tc.tail, maxWork)[0]
			if !always.Skipped || always.MaySkip {
				t.Errorf("%s: lost definite skip", tc.path)
			}
			body := tc.start + tc.condition + tc.skip + tc.end + tc.tail
			full := read(tc.path, body, maxWork)[0]
			cut := read(tc.path, body, full.Cost.Work/2)[0]
			if !slices.Contains(cut.Cost.Limits, graph.WorkLimit) || full.Skipped || !full.MaySkip || cut.Skipped || !cut.MaySkip {
				t.Errorf("%s: skip %v/%v full, %v/%v with limits %v", tc.path, full.Skipped, full.MaySkip, cut.Skipped, cut.MaySkip, cut.Cost.Limits)
			}
		}
	})

	t.Run("a stop while computing a returned value still hides later checks", func(t *testing.T) {
		for path, source := range map[string]string{
			"test_scale.py": "def scale(n):\n" + strings.Repeat("    n = n + 1\n", 60) + "    return n\ndef test_scale():\n    assert 1 == 1\n    x = scale(2)\n    assert x == 62\n",
			"scale_test.go": "package p\nimport \"testing\"\nfunc scale(n int) int {\n" + strings.Repeat("n=n+1\n", 60) + "return n\n}\nfunc TestScale(t *testing.T){\nif 1!=1{t.Fatal()}\nx:=scale(2)\nif x!=62{t.Fatal()}\n}\n",
		} {
			full := read(path, source, maxWork)[0]
			if len(full.Checks) != 2 || !full.ChecksClosed() || full.Incomplete() {
				t.Fatalf("%s: full walk has %d checks, gaps %v", path, len(full.Checks), full.Reasons)
			}
			cut := read(path, source, full.Cost.Work/2)[0]
			if len(cut.Checks) != 1 || cut.ChecksClosed() || cut.Widest() != graph.DeclarationExtent || !slices.Equal(cut.Reasons, []string{graph.WorkLimit}) {
				t.Fatalf("%s: got %d checks, extent %v and gaps %v", path, len(cut.Checks), cut.Widest(), cut.Reasons)
			}
			if _, known := cut.OnModeledPath(cut.Checks[0]); known {
				t.Errorf("%s: definite path after a partial return", path)
			}
		}
	})

	t.Run("dead arm consumes the declaration budget", func(t *testing.T) {
		for _, tc := range []struct{ path, head, step, end, check, tail string }{
			{"test_arm.py", "def test_count():\n    n = 1\n    if False:\n        assert n == 1\n", "        n += 1\n", "", "    assert n == 1\n", ""},
			{"arm_test.go", "package p\nimport \"testing\"\nfunc TestCount(t *testing.T){\nn:=1\nif false {\nif n!=1 { t.Fatal() }\n", "n++\n", "}\n", "if n!=1 { t.Fatal() }\n", "}\n"},
		} {
			for _, tail := range []string{"", tc.check} {
				text := tc.head + strings.Repeat(tc.step, 40) + tc.end + tail + tc.tail
				full := read(tc.path, text, maxWork)[0]
				want := 1
				if tail != "" {
					want++
				}
				if full.Incomplete() || len(full.Checks) != want {
					t.Fatalf("%s: got %d checks, want %d, unknowns %v", tc.path, len(full.Checks), want, full.Reasons)
				}
				if on, _ := full.OnModeledPath(full.Checks[0]); on {
					t.Fatalf("%s: unreachable check became live", tc.path)
				}
				if tail != "" {
					if live, known := full.OnModeledPath(full.Checks[1]); !live || !known {
						t.Fatalf("%s: trailing check lost its path", tc.path)
					}
				}
				budget := full.Cost.Work / 2
				cut := read(tc.path, text, budget)[0]
				if cut.Cost.Work <= budget || len(cut.Checks) != 1 || !cut.Incomplete() || len(cut.Cost.Limits) != 1 || !slices.Contains(cut.Reasons, cut.Cost.Limits[0]) {
					t.Errorf("%s: stopped after %d checks at cost %+v with reasons %v", tc.path, len(cut.Checks), cut.Cost, cut.Reasons)
				}
			}
		}
	})

	t.Run("a subtest depth limit is local to the arm", func(t *testing.T) {
		deep := strings.Repeat("t.Run(\"part\", func(t *testing.T) {\n", maxDepth+1) + strings.Repeat("})\n", maxDepth+1)
		for _, again := range []bool{false, true} {
			text := "package p\nimport \"testing\"\nfunc TestA(t *testing.T) {\nif false {\n" + deep + "}\n"
			if again {
				text += deep
			}
			tests := read("arm_test.go", text+"if 1 != 1 { t.Fatal() }\n}\n", maxWork)
			outer := tests[0]
			if len(outer.Checks) != 1 || slices.Contains(outer.Cost.Limits, "subtest depth limit") != again || slices.Contains(outer.Reasons, "subtest depth limit") != again {
				t.Errorf("second arm %v: %s has %d checks, limits %v, reasons %v", again, outer.Name, len(outer.Checks), outer.Cost.Limits, outer.Reasons)
			}
			if !slices.ContainsFunc(tests[1:], func(child *graph.Test) bool {
				return slices.Contains(child.Cost.Limits, "subtest depth limit")
			}) {
				t.Errorf("second arm %v: no depth-limited child in %d tests", again, len(tests))
			}
		}
	})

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
		if !slices.Contains(got.Cost.Limits, graph.WorkLimit) || !got.Incomplete() || !slices.Contains(got.Reasons, graph.WorkLimit) {
			t.Errorf("last-step overshoot not recorded: cost=%+v incomplete=%v reasons=%v", got.Cost, got.Incomplete(), got.Reasons)
		}
	})

	t.Run("writes to one row held by several views", func(t *testing.T) {
		const n = 16
		source := func(element string) string {
			var text strings.Builder
			text.WriteString("package shop\nimport \"testing\"\nfunc TestRows(t *testing.T){\n")
			text.WriteString("row:=[]bool{false}; other:=[]bool{false}; _=other; grid:=[][]bool{row}; tail:=grid[:]\n")
			for i := range n {
				fmt.Fprintf(&text, "g%d:=[][]bool{%s}; v%d:=g%d[:]; _=v%d\n", i, element, i, i, i)
			}
			text.WriteString("tail[0][0]=false\n")
			text.WriteString(strings.Repeat("row[0]=true\n", n))
			text.WriteString("if !tail[0][0] {t.Error()}\n}")
			return text.String()
		}
		scan := func(element string, budget int) *graph.Test {
			t.Helper()
			tests := read("rows_test.go", source(element), budget)
			if len(tests) != 1 {
				t.Fatalf("got %d tests", len(tests))
			}
			return tests[0]
		}
		control, shared := scan("other", maxWork), scan("row", maxWork)
		if shared.Incomplete() || control.Incomplete() || shared.Cost.Work-control.Cost.Work < n*n*valueCost {
			t.Fatalf("expected complete scans charging for the shared writes, got %v and %v", shared.Cost, control.Cost)
		}
		budget := control.Cost.Work
		if small := scan("other", budget); small.Incomplete() || len(small.Checks) != 1 {
			t.Errorf("independent rows lost a check: %v", small.Cost)
		}
		if limited := scan("row", budget); !limited.Incomplete() || !slices.Contains(limited.Cost.Limits, graph.WorkLimit) {
			t.Errorf("shared writes bypassed the work allowance: %v", limited.Cost)
		}
	})

	t.Run("recorded call fan-out charges late deps and stops at budget", func(t *testing.T) {
		const calls, reads = 40, 10
		// Hold AST shape, call count, and check count constant; vary only whether
		// the 40 calls reach the observed double m (400 late deps vs 0 late deps).
		shape := func(callee string) string {
			return "from unittest.mock import Mock\n\ndef test_a():\n    m = Mock()\n    other = Mock()\n" +
				strings.Repeat("    "+callee+"(1)\n", calls) +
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
		// graph.WorkLimit while the identical-shape fan-out hits graph.WorkLimit.
		controlAtBudget := read("test_a.py", shape("other"), control.Cost.Work)[0]
		if slices.Contains(controlAtBudget.Cost.Limits, graph.WorkLimit) {
			t.Errorf("control unexpectedly hit work limit at its own cost: %+v", controlAtBudget.Cost)
		}
		fanoutAtBudget := read("test_a.py", shape("m"), control.Cost.Work)[0]
		if !slices.Contains(fanoutAtBudget.Cost.Limits, graph.WorkLimit) || !fanoutAtBudget.Incomplete() {
			t.Errorf("fan-out bypassed work limit at control budget: cost=%+v incomplete=%v", fanoutAtBudget.Cost, fanoutAtBudget.Incomplete())
		}
	})

	t.Run("a child read after its parent stops still sees loop writes", func(t *testing.T) {
		for _, tc := range []struct {
			name, seed, update string
			reachable          bool
		}{
			{"enclosing", "first=true", "first=false", true},
			{"local", "first:=true", "first=false", true},
			{"shadow", "first=true", "first:=false; _=first", false},
		} {
			for _, stop := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stop=%v", tc.name, stop), func(t *testing.T) {
					prelude := ""
					if stop {
						prelude = strings.Repeat("_ = 1\n", 600)
					}
					text := `package rows
import "testing"
func TestRows(t *testing.T) {
 var first bool
 _ = first
 ` + prelude + `
 t.Run("body", func(t *testing.T) {
    ` + tc.seed + `
    for _, row := range []int{0,1,2} {
        if first { ` + tc.update + `; continue }
        if row == 2 { t.Error("last") }
    }
 })
}
`
					tests := read("rows_test.go", text, 300)
					if len(tests) != 2 || slices.Contains(tests[0].Cost.Limits, graph.WorkLimit) != stop {
						t.Fatalf("parent limit %v, tests %+v", stop, tests)
					}
					child := tests[1]
					if len(child.Checks) != 1 || child.Incomplete() != stop {
						t.Fatalf("child: %+v", child)
					}
					local := slices.ContainsFunc(child.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, child.Checks[0]) })
					if hit, known := child.OnModeledPath(child.Checks[0]); local != tc.reachable || known == stop || hit != (!stop && tc.reachable) {
						t.Errorf("local %t, reach (%t,%t), want local %t, stopped %t", local, hit, known, tc.reachable, stop)
					}
				})
			}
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
			if !slices.Contains(x.Cost.Limits, graph.WorkLimit) || !x.Incomplete() {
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
		tests, _, err := l.File(tree, graph.FileLimit)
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
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, graph.WorkLimit) || x.Cost.Work != rowWork {
				t.Errorf("test_first row %d should complete: cost=%+v incomplete=%v", i, x.Cost, x.Incomplete())
			}
		}
		for i := 3; i < 6; i++ {
			x := got[i]
			if x.RowKind != graph.IndexedRow || len(x.Parameters) != 0 {
				t.Errorf("unread row %d lost its registration or gained inputs: %v", i, x)
			}
			if !x.Cost.Unread || x.Cost.Work != 0 || !x.Incomplete() || !slices.Contains(x.Cost.Limits, graph.WorkLimit) || !slices.Contains(x.Reasons, graph.WorkLimit) {
				t.Errorf("test_first row %d should be unread at work limit: cost=%+v incomplete=%v reasons=%v", i, x.Cost, x.Incomplete(), x.Reasons)
			}
		}
		for i := 6; i < 9; i++ {
			x := got[i]
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, graph.WorkLimit) || x.Cost.Work != rowWork {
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
		if boundary.Cost.Unread || boundary.Cost.Work <= 0 || !boundary.Incomplete() || !slices.Contains(boundary.Cost.Limits, graph.WorkLimit) || !slices.Contains(boundary.Reasons, graph.WorkLimit) {
			t.Errorf("boundary row should hit work limit mid-row: cost=%+v incomplete=%v reasons=%v", boundary.Cost, boundary.Incomplete(), boundary.Reasons)
		}
		for i := 3; i < 6; i++ {
			if !got[i].Cost.Unread || got[i].Cost.Work != 0 || !slices.Contains(got[i].Cost.Limits, graph.WorkLimit) {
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
			if x.Incomplete() || x.Cost.Unread || slices.Contains(x.Cost.Limits, graph.WorkLimit) {
				t.Errorf("control[%d] (%s) unexpectedly limited: cost=%+v incomplete=%v", i, x.Name, x.Cost, x.Incomplete())
			}
		}
	})
}

func TestLoweredUnknownsAreSettledAndRaceFree(t *testing.T) {
	src := `package demo

import "testing"

func known(x int) int { return x + 1 }

func TestParent(t *testing.T) {
	a := unknownA(1)
	b := unknownB(a)
	k := known(1)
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
	if b != 3 || k != 2 {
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
	tests, _, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).File(tree, graph.FileLimit)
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

	// Precompute expected reach answers from unsettled copies only, keeping the
	// lowered graphs cold until concurrent readers start.
	type detail struct{ reached, uncertain, bounded bool }
	type expected struct {
		anyR, anyU bool
		perUnknown []detail
	}
	want := make([][]expected, len(tests))
	sawReached, sawUnrelated := false, false
	for ti, gt := range tests {
		unsettled := &graph.Test{Name: gt.Name}
		for _, u := range gt.Unknowns {
			unsettled.Unknowns = append(unsettled.Unknowns, &graph.Unknown{
				Reason:   u.Reason,
				Site:     u.Site,
				Extent:   u.Extent,
				Call:     u.Call,
				Reach:    u.Reach,
				MayCheck: u.MayCheck,
				MayExit:  u.MayExit,
				Jumps:    u.Jumps,
				OfPath:   u.OfPath,
			})
		}
		want[ti] = make([]expected, len(gt.Values))
		for vi, v := range gt.Values {
			anyR, anyU := unsettled.ReachedState(v)
			if anyR {
				sawReached = true
			}
			if !anyR && !anyU && v.Origin != nil && v.Origin.Name == "known" {
				sawUnrelated = true
			}
			per := make([]detail, len(unsettled.Unknowns))
			for ui, u := range unsettled.Unknowns {
				r, unc, b := u.ReachesDetail(v)
				per[ui] = detail{r, unc, b}
			}
			want[ti][vi] = expected{anyR: anyR, anyU: anyU, perUnknown: per}
		}
	}
	if !sawReached || !sawUnrelated {
		t.Fatalf("expected both reached (%v) and unrelated (%v) pairs in fixture", sawReached, sawUnrelated)
	}

	// Release concurrent readers simultaneously onto the cold lowered graphs.
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for ti, gt := range tests {
				for vi, v := range gt.Values {
					w := want[ti][vi]
					gotR, gotU := gt.ReachedState(v)
					if gotR != w.anyR || gotU != w.anyU {
						errs <- gt.Name + " ReachedState mismatch"
						return
					}
					for ui, u := range gt.Unknowns {
						r, unc, b := u.ReachesDetail(v)
						if (detail{r, unc, b}) != w.perUnknown[ui] {
							errs <- gt.Name + " ReachesDetail mismatch"
							return
						}
					}
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
}

func TestSummaryWritesExcludeUnrelatedLocals(t *testing.T) {
	lowerFiles := func(files map[string]string) *graph.Test {
		t.Helper()
		var trees []*syntax.Tree
		var target *syntax.Tree
		for name, src := range files {
			surface, _ := language.ForPath(name)
			tree, err := syntax.Parse(name, surface, []byte(src))
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			trees = append(trees, tree)
			if name == "test_a.py" {
				target = tree
			}
		}
		set := frameworks.Builtin()
		p := resolve.New(trees, nil, set, nil)
		l := New(p, set, nil)
		got, _, err := l.File(target, graph.FileLimit)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d tests, want 1", len(got))
		}
		return got[0]
	}

	t.Run("unrelated function local alias does not pollute lowered values", func(t *testing.T) {
		got := lowerFiles(map[string]string{
			"store.py": `class Store:
    def __init__(self):
        self.items = {}
    def put(self, k, v):
        self.items[k] = v

def unrelated_worker(s):
    unrelated_local = s.items
    return unrelated_local
`,
			"test_a.py": `from store import Store

def test_a():
    s = Store()
    s.put("a", 1)
    s.put("b", 2)
    assert s.items
`,
		})
		for _, v := range got.Values {
			if v.Raw == "unrelated_local" {
				t.Fatalf("unrelated function local leaked into lowered test values: %+v", v)
			}
		}
	})

	t.Run("control: module global written by callee still becomes unknown with PossibleWriter", func(t *testing.T) {
		got := lowerFiles(map[string]string{
			"store.py": `shared_counter = 0

def bump():
    global shared_counter
    shared_counter = 1
`,
			"test_a.py": `import store

def test_a():
    before = store.shared_counter
    store.bump()
    after = store.shared_counter
    assert after == before
`,
		})
		sawLost := false
		for _, v := range got.Values {
			if v.PossibleWriter != nil && v.Unknown {
				sawLost = true
				break
			}
		}
		if !sawLost {
			t.Fatalf("expected callee write to module global to record a PossibleWriter value")
		}
	})

	t.Run("control: active caller alias to mutated object loses prior certainty", func(t *testing.T) {
		got := lowerFiles(map[string]string{
			"store.py": `class Store:
    def __init__(self):
        self.items = {}
    def put(self, k, v):
        self.items[k] = v
`,
			"test_a.py": `from store import Store

def test_a():
    s = Store()
    s.items = {"a": 0}
    local = s.items
    s.put("a", 1)
    assert local["a"] == 0
`,
		})
		if len(got.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(got.Checks))
		}
		chk := got.Checks[0]
		if len(chk.Operands) == 0 {
			t.Fatalf("check has no operands: %+v", chk)
		}
		lhs := chk.Operands[0]
		if !lhs.Unknown && lhs.PossibleWriter == nil {
			t.Fatalf("active caller alias retained stale certainty after s.put: lhs=%+v", lhs)
		}
	})

	t.Run("control: escaped closure from returned factory loses captured binding", func(t *testing.T) {
		got := lowerFiles(map[string]string{
			"test_a.py": `def make_counter():
    count = 0
    def inc():
        nonlocal count
        count = 1
    def check():
        assert count == 0
    return inc, check

def test_a():
    inc, check = make_counter()
    unknown_run(inc)
    check()
`,
		})
		if len(got.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(got.Checks))
		}
		chk := got.Checks[0]
		if len(chk.Operands) == 0 {
			t.Fatalf("check has no operands: %+v", chk)
		}
		lhs := chk.Operands[0]
		if !lhs.Unknown || lhs.PossibleWriter == nil {
			t.Fatalf("escaped factory closure did not invalidate captured count: lhs=%+v", lhs)
		}
	})

	t.Run("control: transitive and mutually capturing escaped closures invalidate once per call", func(t *testing.T) {
		for name, src := range map[string]string{
			"transitive wrapper": `def test_a():
    calls = 0
    def key():
        nonlocal calls
        calls += 1
    async def async_key():
        return key()
    before = calls
    unknown_run(async_key)
    assert calls == before
`,
			"mutually capturing closures": `def test_a():
    calls = 0
    def first():
        return second()
    def second():
        nonlocal calls
        calls += 1
        return first()
    before = calls
    unknown_run(first)
    assert calls == before
`,
		} {
			t.Run(name, func(t *testing.T) {
				got := lowerFiles(map[string]string{"test_a.py": src})
				if len(got.Checks) != 1 {
					t.Fatalf("got %d checks, want 1", len(got.Checks))
				}
				chk := got.Checks[0]
				if len(chk.Operands) != 2 {
					t.Fatalf("got %d operands, want 2: %+v", len(chk.Operands), chk.Operands)
				}
				lhs, rhs := chk.Operands[0], chk.Operands[1]
				if !lhs.Unknown || lhs.PossibleWriter == nil {
					t.Fatalf("calls was not invalidated by escaped writer: lhs=%+v", lhs)
				}
				if lhs == rhs {
					t.Fatalf("snapshot comparison still shares identical value after escaped writer")
				}
				// Verify single-pass deduplication: only one lost value for calls
				// is created for the single unknown_run escape event.
				lostCalls := 0
				for _, v := range got.Values {
					if v.Raw == "calls" && v.PossibleWriter == lhs.PossibleWriter {
						lostCalls++
					}
				}
				if lostCalls != 1 {
					t.Fatalf("expected 1 invalidated value for calls per escape event, got %d", lostCalls)
				}
			})
		}
	})
}

func TestWorkBudgetStopsGenerationPromptly(t *testing.T) {
	var body strings.Builder
	body.WriteString("def test_branchy(flag):\n    a = make(0)\n    b = make(1)\n    c = make(2)\n")
	for i := range 40 {
		fmt.Fprintf(&body, "    if flag(%d):\n        a = make(%d)\n        b = make(%d)\n        c = make(%d)\n", i, i+10, i+20, i+30)
	}
	body.WriteString("    assert a == b\n")

	lowerWithBudget := func(budget int) *graph.Test {
		t.Helper()
		surface, _ := language.ForPath("test_a.py")
		tree, err := syntax.Parse("test_a.py", surface, []byte(body.String()))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
		l := New(p, set, nil)
		l.budget = budget
		got, _, err := l.File(tree, graph.FileLimit)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d tests, want 1", len(got))
		}
		return got[0]
	}

	full := lowerWithBudget(maxWork)
	if slices.Contains(full.Cost.Limits, graph.WorkLimit) {
		t.Fatalf("control hit graph.WorkLimit unexpectedly: %+v", full.Cost)
	}
	budget := full.Cost.Work / 4
	if budget < 100 {
		t.Fatalf("unexpectedly small control work %d", full.Cost.Work)
	}
	limited := lowerWithBudget(budget)
	if !slices.Contains(limited.Cost.Limits, graph.WorkLimit) || !limited.Incomplete() {
		t.Fatalf("expected graph.WorkLimit and Incomplete, got cost=%+v incomplete=%v", limited.Cost, limited.Incomplete())
	}
	if limited.Cost.Work > budget+budget/4+128 {
		t.Fatalf("work overshot budget %d too far: got %d (full=%d)", budget, limited.Cost.Work, full.Cost.Work)
	}
}
