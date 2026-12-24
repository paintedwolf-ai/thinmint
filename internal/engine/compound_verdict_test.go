package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerGoTest(t *testing.T, source string) (*arena, *graph.Test) {
	t.Helper()
	lang, ok := language.ForPath("a_test.go")
	if !ok {
		t.Fatal("missing go language surface")
	}
	tree, err := syntax.Parse("a_test.go", lang, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	set := frameworks.Builtin()
	l := graphlower.New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
	tests, _, err := l.File(tree)
	if err != nil || len(tests) != 1 {
		t.Fatalf("got %d tests, err=%v", len(tests), err)
	}
	a := newArena()
	a.wrap(tests[0])
	return a, tests[0]
}

func TestCompoundVerdictFallbackExitEngineSafety(t *testing.T) {
	build := func(branches int) string {
		var b strings.Builder
		b.WriteString("package a\n\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\n\nfunc TestCompoundPaths(t *testing.T) {\n")
		for i := 0; i < branches; i++ {
			b.WriteString("\tif cond() {\n\t\tassert.True(t, step())\n\t}\n")
		}
		b.WriteString("\tif !assert.True(t, a() && b()) {\n\t\treturn\n\t}\n\tassert.True(t, after())\n}\n")
		return b.String()
	}

	// Over maxPaths: must hit path limit, never model a path as successful, and
	// never panic when evaluating exit facts on the arena.
	a, over := lowerGoTest(t, build(9))
	if !slices.Contains(over.Cost.Limits, "path limit") {
		t.Fatalf("over maxPaths: expected path limit, got %v", over.Cost.Limits)
	}
	if len(over.Checks) == 0 {
		t.Fatal("over maxPaths: expected checks")
	}
	anyCheck := a.wrap(over.Checks[0])
	for _, p := range over.Paths {
		if over.IsPathSuccessful(p) {
			t.Errorf("over maxPaths: path after compound failure was modeled as successful")
		}
		for _, ex := range p.Exits {
			en := a.wrap(ex)
			_ = a.fact("exit_kind", []any{en, "fail"})
			_ = a.fact("exit_check", []any{en, anyCheck})
			_ = a.fact("precedes_in_region", []any{en, anyCheck})
		}
	}

	// Verify Exit.Check == nil on a returning path retains the fact of failure
	// without inventing a specific conjunct or panicking in arena facts.
	nilCheckExit := &graph.Exit{Kind: "fail", Region: over.Regions[0]}
	returnPath := &graph.Path{Exits: []*graph.Exit{nilCheckExit, {Kind: "return", Region: over.Regions[0]}}}
	if over.IsPathSuccessful(returnPath) {
		t.Error("returning path with Check==nil fail exit was modeled as successful")
	}
	en := a.wrap(nilCheckExit)
	if got := a.fact("exit_check", []any{en, anyCheck}); got != query.False {
		t.Errorf("nil-check exit_check = %v, want false", got)
	}
	if got := a.fact("exit_kind", []any{en, "fail"}); got != query.True {
		t.Errorf("nil-check exit_kind = %v, want true", got)
	}

	// Below maxPaths control: returning paths carry fail exits and are not successful.
	ua, under := lowerGoTest(t, build(1))
	sawReturn := false
	for _, p := range under.Paths {
		if !p.HasExit("return") {
			continue
		}
		sawReturn = true
		if under.IsPathSuccessful(p) {
			t.Errorf("under maxPaths: returning path after compound failure was modeled as successful")
		}
		sawFail := false
		for _, ex := range p.Exits {
			if ua.fact("exit_kind", []any{ua.wrap(ex), "fail"}) == query.True {
				sawFail = true
			}
		}
		if !sawFail {
			t.Errorf("under maxPaths: returning path missing fail exit")
		}
	}
	if !sawReturn {
		t.Fatal("under maxPaths: expected at least one returning path")
	}
}
