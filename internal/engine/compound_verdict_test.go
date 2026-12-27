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

func TestCompoundVerdictEnginePathsAndNilCheckExit(t *testing.T) {
	lang, ok := language.ForPath("a_test.go")
	if !ok {
		t.Fatal("missing go language surface")
	}
	lowerGo := func(branches int) (*arena, *graph.Test) {
		var b strings.Builder
		b.WriteString("package a\n\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\n\nfunc TestCompound(t *testing.T) {\n")
		for i := 0; i < branches; i++ {
			b.WriteString("\tif cond() {\n\t\tassert.True(t, step())\n\t}\n")
		}
		b.WriteString("\tif !assert.True(t, a() && b()) {\n\t\treturn\n\t}\n\tassert.True(t, after())\n}\n")
		tree, err := syntax.Parse("a_test.go", lang, []byte(b.String()))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := graphlower.New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		tests, _, err := l.File(tree, graph.FileLimit)
		if err != nil || len(tests) != 1 {
			t.Fatalf("got %d tests, err=%v", len(tests), err)
		}
		a := newArena()
		a.wrap(tests[0])
		return a, tests[0]
	}

	// Below maxPaths: returning failure paths carry explicit fail exits and are
	// not successful, while the continuing control path remains successful.
	a, under := lowerGo(1)
	anyCheck := a.wrap(under.Checks[0])
	sawReturnFail, sawPass := false, false
	for _, p := range under.Paths {
		if !p.HasExit("return") {
			if under.IsPathSuccessful(p) {
				sawPass = true
			}
			continue
		}
		if p.Unknown || under.IsPathSuccessful(p) {
			t.Errorf("returning path unknown=%v successful=%v, want false/false", p.Unknown, under.IsPathSuccessful(p))
		}
		for _, ex := range p.Exits {
			en := a.wrap(ex)
			if a.fact("exit_kind", []any{en, "fail"}) == query.True {
				sawReturnFail = true
			}
			_ = a.fact("exit_check", []any{en, anyCheck})
			_ = a.fact("precedes_in_region", []any{en, anyCheck})
		}
	}
	if !sawReturnFail || !sawPass {
		t.Errorf("under maxPaths: sawReturnFail=%v, sawPass=%v, want both true", sawReturnFail, sawPass)
	}

	// Over maxPaths: assert path-limit uncertainty rather than assuming !IsSuccessful
	// for every path, and verify any retained non-unknown returning path carries a fail exit.
	oa, over := lowerGo(9)
	if !slices.Contains(over.Cost.Limits, "path limit") {
		t.Fatalf("over maxPaths: expected path limit, got %v", over.Cost.Limits)
	}
	sawUnknown := false
	for _, p := range over.Paths {
		if p.Unknown {
			sawUnknown = true
			continue
		}
		if p.HasExit("return") && over.IsPathSuccessful(p) {
			t.Error("over maxPaths: non-unknown returning path modeled as successful")
		}
	}
	if !sawUnknown {
		t.Error("over maxPaths: expected collapsed path to record Unknown uncertainty")
	}

	// Direct consumer safety: Exit.Check == nil does not panic and evaluates cleanly.
	nilExit := oa.wrap(&graph.Exit{Kind: "fail", Region: over.Regions[0]})
	if got := oa.fact("exit_check", []any{nilExit, oa.wrap(over.Checks[0])}); got != query.False {
		t.Errorf("nil-check exit_check = %v, want false", got)
	}
	if got := oa.fact("exit_kind", []any{nilExit, "fail"}); got != query.True {
		t.Errorf("nil-check exit_kind = %v, want true", got)
	}
}
