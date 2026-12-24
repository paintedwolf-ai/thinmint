package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestSubtestRelianceOwnership exercises the real subtest.run path through
// Lowerer.noting with enough parent assumptions (> linearDedupLimit) to
// activate the map index:
// (1) subtest without captured writes stays isolated and allows the parent to
// record the same assumption later, (2) subtest with captured writes propagates
// its assumptions to the parent, and (3) nested child subtests stay isolated.
func TestSubtestRelianceOwnership(t *testing.T) {
	var imports, calls strings.Builder
	for i := range 18 {
		fmt.Fprintf(&imports, "\t\"example.com/ext/p%02d\"\n", i)
		fmt.Fprintf(&calls, "\t_ = p%02d.Work()\n", i)
	}
	files := map[string]string{
		"a/a.go": "package a\nimport (\n\t\"testing\"\n\t\"example.com/ext/alpha\"\n\t\"example.com/ext/alpha2\"\n)\ntype R struct{}\nfunc (R) Run(t *testing.T) { if alpha.Work() == 0 { t.Fatal() }; _ = alpha2.Work() }\n",
		"b/b.go": "package b\nimport (\n\t\"testing\"\n\t\"example.com/ext/beta\"\n\t\"example.com/ext/beta2\"\n)\ntype R struct{}\nfunc (R) Run(t *testing.T) { if beta.Work() == 0 { t.Fatal() }; _ = beta2.Work() }\n",
		"c/c.go": "package c\nimport (\n\t\"testing\"\n\t\"example.com/ext/gamma\"\n\t\"example.com/ext/gamma2\"\n)\ntype R struct{}\nfunc (R) Run(t *testing.T) { if gamma.Work() == 0 { t.Fatal() }; _ = gamma2.Work() }\n",
		"demo_test.go": fmt.Sprintf(`package demo

import (
	"testing"
	"demo/a"
	"demo/b"
	"demo/c"
%s)

type runner interface{ Run(*testing.T) }

func TestParent(t *testing.T) {
%s	t.Run("no-write", func(t *testing.T) {
		var r runner = b.R{}
		r.Run(t)
	})
	x := 0
	t.Run("with-write", func(t *testing.T) {
		x = 1
		var r runner = c.R{}
		r.Run(t)
	})
	t.Run("outer", func(t *testing.T) {
		t.Run("inner-no-write", func(t *testing.T) {
			var r runner = a.R{}
			r.Run(t)
		})
		_ = x
	})
	var r runner = b.R{}
	r.Run(t)
}
`, imports.String(), calls.String()),
	}

	surface, ok := language.ForPath("demo_test.go")
	if !ok {
		t.Fatal("missing go surface")
	}
	var trees []*syntax.Tree
	var testTree *syntax.Tree
	for name, src := range files {
		tr, err := syntax.Parse(name, surface, []byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		trees = append(trees, tr)
		if name == "demo_test.go" {
			testTree = tr
		}
	}
	support := map[string][]byte{"go.mod": []byte("module demo\n")}
	set := frameworks.Builtin()
	prog := resolve.New(trees, support, set, nil)
	l := New(prog, set, lifecycle.New(prog, set, support))
	tests, _, err := l.File(testTree)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*graph.Test{}
	for _, tc := range tests {
		byName[tc.Name] = tc
	}
	hasName := func(tc *graph.Test, name string) bool {
		return tc != nil && slices.ContainsFunc(tc.Assumed, func(a graph.Assumption) bool { return a.Name == name })
	}

	parent := byName["TestParent"]
	noWrite := byName["TestParent/no-write"]
	withWrite := byName["TestParent/with-write"]
	outer := byName["TestParent/outer"]
	inner := byName["TestParent/outer/inner-no-write"]
	for _, want := range []string{"TestParent", "TestParent/no-write", "TestParent/with-write", "TestParent/outer", "TestParent/outer/inner-no-write"} {
		if byName[want] == nil {
			t.Fatalf("missing lowered test %q", want)
		}
	}

	if !hasName(noWrite, "beta") {
		t.Errorf("no-write subtest missing beta assumption: %v", noWrite.Assumed)
	}
	if !hasName(withWrite, "gamma") {
		t.Errorf("with-write subtest missing gamma assumption: %v", withWrite.Assumed)
	}
	if !hasName(inner, "alpha") {
		t.Errorf("inner-no-write subtest missing alpha assumption: %v", inner.Assumed)
	}
	if hasName(outer, "alpha") {
		t.Errorf("outer subtest leaked alpha assumption from inner-no-write")
	}
	if hasName(parent, "alpha") {
		t.Errorf("parent leaked alpha assumption from nested inner-no-write")
	}
	if !hasName(parent, "gamma") {
		t.Errorf("parent missing gamma assumption propagated from with-write")
	}
	if !hasName(parent, "beta") {
		t.Errorf("parent missing beta assumption read after no-write subtest")
	}
	if !hasName(inner, "p00") || !hasName(inner, "p17") {
		t.Errorf("nested subtest missing inherited parent assumptions")
	}
}

func TestThrowingCallExcludedFromPathReturnAssumptions(t *testing.T) {
	t.Parallel()
	gt := testOf(t, "py", "try:\n    cli_run()\nexcept Exception:\n    pass\n", "")
	var sawReturnPath, sawThrowPath bool
	for _, p := range gt.Paths {
		hasCaughtThrow := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
			return ex != nil && ex.Implicit && ex.Caught && ex.Kind == "throw"
		})
		assumesCLIRun := slices.ContainsFunc(p.Assumptions, func(op *graph.Operation) bool {
			return op != nil && op.Name == "cli_run"
		})
		if hasCaughtThrow {
			sawThrowPath = true
			if assumesCLIRun {
				t.Errorf("throwing path must not assume cli_run returned: %+v", p.Assumptions)
			}
		} else {
			sawReturnPath = true
			if !assumesCLIRun {
				t.Errorf("normal-return path should assume unknown cli_run returned: %+v", p.Assumptions)
			}
		}
	}
	if !sawThrowPath || !sawReturnPath {
		t.Fatalf("expected both throwing and returning paths, got sawThrow=%v sawReturn=%v", sawThrowPath, sawReturnPath)
	}

	// A helper invoked twice at one call site: visit 1 returns and visit 2 throws.
	// The path that catches visit 2's throw MUST retain visit 1's return assumption.
	rep := testOf(t, "py", "call_once()\ntry:\n    call_once()\nexcept Exception:\n    pass\n", "def call_once():\n    cli_run()\n")
	var sawSecondThrow bool
	for _, p := range rep.Paths {
		hasCaughtThrow := slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool {
			return ex != nil && ex.Implicit && ex.Caught && ex.Kind == "throw"
		})
		if !hasCaughtThrow {
			continue
		}
		sawSecondThrow = true
		cliAssumptions := 0
		for _, op := range p.Assumptions {
			if op != nil && op.Name == "cli_run" {
				cliAssumptions++
			}
		}
		if cliAssumptions != 1 {
			t.Errorf("second-visit throwing path should retain exactly 1 return assumption for visit 1, got %d (%+v)", cliAssumptions, p.Assumptions)
		}
	}
	if !sawSecondThrow {
		t.Fatalf("expected a caught throwing path for the second call_once() visit")
	}
}

func BenchmarkRelianceAdd(b *testing.B) {
	for _, n := range []int{16, 256, 2048} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			items := make([]resolve.Assumption, n)
			for i := range n {
				items[i] = resolve.Assumption{Reason: resolve.SetsElsewhere, Name: fmt.Sprintf("a%d", i)}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var r resolve.Assumptions
				for i := range n {
					r.Add(items[i], items[i])
				}
			}
		})
	}
}
