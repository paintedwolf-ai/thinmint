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
	firstCheck := a.wrap(under.Checks[0])
	afterCheck := a.wrap(under.Checks[len(under.Checks)-1])
	sawReturnFail, sawPass, sawExitCheckTrue, sawBranchReturnFalse := false, false, false, false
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
			if ex.Check != nil {
				if got := a.fact("exit_check", []any{en, a.wrap(ex.Check)}); got != query.True {
					t.Errorf("exit_check on own check = %v, want true", got)
				} else {
					sawExitCheckTrue = true
				}
				if got := a.fact("exit_check", []any{en, afterCheck}); got != query.False {
					t.Errorf("exit_check on distinct trailing check = %v, want false", got)
				}
			} else if got := a.fact("exit_check", []any{en, firstCheck}); got != query.False {
				t.Errorf("exit_check on nil-check exit = %v, want false", got)
			}
			if ex.Kind == "return" {
				if got := a.fact("precedes_in_region", []any{en, afterCheck}); got != query.False {
					t.Errorf("precedes_in_region(branch return, outer afterCheck) = %v, want false", got)
				} else {
					sawBranchReturnFalse = true
				}
				if got := a.fact("precedes_in_region", []any{en, firstCheck}); got != query.False {
					t.Errorf("precedes_in_region(branch return, earlierCheck) = %v, want false", got)
				}
			}
		}
	}
	if !sawReturnFail || !sawPass || !sawExitCheckTrue || !sawBranchReturnFalse {
		t.Errorf("under maxPaths: sawReturnFail=%v, sawPass=%v, sawExitCheckTrue=%v, sawBranchReturnFalse=%v, want all true",
			sawReturnFail, sawPass, sawExitCheckTrue, sawBranchReturnFalse)
	}
	bodyExitEarly := a.wrap(&graph.Exit{Kind: "return", Region: under.Regions[0], Order: 0})
	if got := a.fact("precedes_in_region", []any{bodyExitEarly, afterCheck}); got != query.True {
		t.Errorf("precedes_in_region(body early exit, afterCheck) = %v, want true", got)
	}
	bodyExitLate := a.wrap(&graph.Exit{Kind: "return", Region: under.Regions[0], Order: 1 << 20})
	if got := a.fact("precedes_in_region", []any{bodyExitLate, afterCheck}); got != query.False {
		t.Errorf("precedes_in_region(body late exit, afterCheck) = %v, want false", got)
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

	// Direct consumer safety: Exit.Check == nil, nil Region, and unowned Check
	// evaluate cleanly to False / Unknown without panicking.
	nilExit := oa.wrap(&graph.Exit{Kind: "fail", Region: over.Regions[0]})
	if got := oa.fact("exit_check", []any{nilExit, oa.wrap(over.Checks[0])}); got != query.False {
		t.Errorf("nil-check exit_check = %v, want false", got)
	}
	if got := oa.fact("exit_kind", []any{nilExit, "fail"}); got != query.True {
		t.Errorf("nil-check exit_kind = %v, want true", got)
	}
	nilRegionExit := oa.wrap(&graph.Exit{Kind: "return"})
	if got := oa.fact("precedes_in_region", []any{nilRegionExit, oa.wrap(over.Checks[0])}); got != query.False {
		t.Errorf("nil-region precedes_in_region = %v, want false", got)
	}
	unownedCheck := oa.wrap(&graph.Check{Expr: "detached"})
	if got := oa.fact("precedes_in_region", []any{nilExit, unownedCheck}); got != query.Unknown {
		t.Errorf("unowned-check precedes_in_region = %v, want unknown", got)
	}
}
