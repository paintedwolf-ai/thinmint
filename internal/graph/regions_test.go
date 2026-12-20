package graph

import (
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestRegionsAndExits(t *testing.T) {
	tests := withTables(t, fw.Builtin(), map[string]string{
		"test_regions.py": `
def test_early_return():
    x = f(1)
    return
    assert x == 3

def test_conditional_return(flag):
    x = f(1)
    if flag:
        return
    assert x == 3
`,
	})
	if len(tests) != 2 {
		t.Fatalf("expected 2 tests, got %d", len(tests))
	}

	// test_early_return: unconditional return exit in body region, and check after return is in an uninvoked region.
	early := tests[0]
	var hasBody, hasUninvoked bool
	for _, r := range early.Regions {
		if r.Kind == "body" {
			hasBody = true
		}
		if r.Kind == "uninvoked" {
			hasUninvoked = true
		}
	}
	if !hasBody || !hasUninvoked {
		t.Fatalf("expected body and uninvoked regions, got %+v", early.Regions)
	}
	if len(early.Exits) != 1 || early.Exits[0].Kind != "return" || !early.Exits[0].Unconditional {
		t.Fatalf("expected 1 unconditional return exit, got %+v", early.Exits)
	}
	if len(early.Checks) != 1 || !early.IsIdle(early.Checks[0]) {
		t.Fatalf("expected 1 idle check after unconditional return, got %d checks (idle=%v)", len(early.Checks), len(early.Checks) > 0 && early.IsIdle(early.Checks[0]))
	}

	// test_conditional_return: conditional return inside branch region.
	cond := tests[1]
	foundBranch := false
	for _, r := range cond.Regions {
		if r.Kind == "branch" && r.Parent != nil && r.Parent.Kind == "body" {
			foundBranch = true
		}
	}
	if !foundBranch {
		t.Fatalf("expected branch region nested under body, got %+v", cond.Regions)
	}
	if len(cond.Exits) != 1 || cond.Exits[0].Kind != "return" || cond.Exits[0].Unconditional {
		t.Fatalf("expected 1 conditional return exit, got %+v", cond.Exits)
	}
}
