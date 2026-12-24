package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestCompoundVerdictFallbackExitEngineSafety(t *testing.T) {
	var b strings.Builder
	b.WriteString("package a\n\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\n\nfunc TestOverMaxPaths(t *testing.T) {\n")
	for i := 0; i < 9; i++ {
		b.WriteString("\tif cond() {\n\t\tassert.True(t, step())\n\t}\n")
	}
	b.WriteString("\tif !assert.True(t, a() && b()) {\n\t\treturn\n\t}\n\tassert.True(t, after())\n}\n")

	a, test := traceTest(t, "a_test.go", b.String())
	if len(test.Checks) == 0 {
		t.Fatal("expected checks in lowered test")
	}
	anyCheck := a.wrap(test.Checks[0])

	sawReturn := false
	for _, p := range test.Paths {
		if !p.HasExit("return") {
			continue
		}
		sawReturn = true
		if test.IsPathSuccessful(p) {
			t.Errorf("returning path after compound failure was modeled as successful")
		}
		sawFail := false
		for _, ex := range p.Exits {
			en := a.wrap(ex)
			if a.fact("exit_kind", []any{en, "fail"}) == query.True {
				sawFail = true
			}
			_ = a.fact("exit_check", []any{en, anyCheck})
			_ = a.fact("precedes_in_region", []any{en, anyCheck})
		}
		if !sawFail {
			t.Errorf("returning path after compound failure missing fail exit")
		}
	}
	if !sawReturn {
		t.Fatal("expected at least one returning path")
	}

	// Verify Exit.Check == nil directly on arena facts does not panic and returns false.
	nilCheckExit := &graph.Exit{Kind: "fail", Region: test.Regions[0]}
	en := a.wrap(nilCheckExit)
	if got := a.fact("exit_check", []any{en, anyCheck}); got != query.False {
		t.Errorf("nil-check exit_check = %v, want false", got)
	}
	if got := a.fact("exit_kind", []any{en, "fail"}); got != query.True {
		t.Errorf("nil-check exit_kind = %v, want true", got)
	}
}
