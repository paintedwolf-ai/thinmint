package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestEscapedNonlocalT406Controls verifies that escaped closures (direct,
// transitive wrappers, and mutually capturing closures) that rebind a nonlocal
// variable invalidate prior snapshots across subsequent calls while keeping the
// snapshot comparison modeled, whereas read-only closures and stable aliases
// still fire T406.
func TestEscapedNonlocalT406Controls(t *testing.T) {
	files := map[string]string{
		"prod.py": `class Client:
    def __init__(self, provider=None):
        self.provider = provider
    def run(self):
        return external_request(self.provider)
`,
		"test_nonlocal.py": `from prod import Client

def test_direct_nonlocal_writer_clears():
    calls = 0
    def key():
        nonlocal calls
        calls += 1
        return calls
    client = Client(provider=key)
    client.run()
    before = calls
    client.run()
    assert calls == before

def test_indirect_escaped_wrapper_clears():
    calls = 0
    def key():
        nonlocal calls
        calls += 1
        return calls
    async def async_key():
        return key()
    client = Client(provider=async_key)
    client.run()
    before = calls
    client.run()
    assert calls == before

def test_mutually_capturing_closures_with_writer_clears():
    calls = 0
    def first():
        return second()
    def second():
        nonlocal calls
        calls += 1
        return first()
    client = Client(provider=first)
    client.run()
    before = calls
    client.run()
    assert calls == before

def test_mutually_capturing_readonly_closures_fires_t406():
    calls = 0
    def first():
        return second()
    def second():
        return first() or calls
    client = Client(provider=first)
    client.run()
    before = calls
    client.run()
    assert calls == before

def test_readonly_closure_still_fires_t406():
    calls = 0
    def peek():
        return calls
    client = Client(provider=peek)
    client.run()
    before = calls
    client.run()
    assert calls == before

def test_stable_alias_still_fires_t406():
    calls = 0
    before = calls
    assert calls == before
`,
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatalf("engine.Scan: %v", err)
	}

	for _, name := range []string{
		"test_direct_nonlocal_writer_clears",
		"test_indirect_escaped_wrapper_clears",
		"test_mutually_capturing_closures_with_writer_clears",
	} {
		d := requireDiagnostic(t, rep, name)
		if d.Checks != 1 {
			t.Errorf("%s: expected 1 modeled snapshot check (not dropped), got %d", name, d.Checks)
		}
		if hasRuleForTest(*rep, "T406", name) {
			t.Errorf("%s: unexpected T406 false positive across escaped nonlocal writer, got %+v", name, findingsForTest(rep, name))
		}
		why, err := engine.ExplainRule(plan, engine.Options{}, "T406", "test_nonlocal.py::"+name)
		if err != nil {
			t.Fatalf("ExplainRule(T406, %s): %v", name, err)
		}
		if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown || why.Bindings[0].Emitted {
			t.Errorf("%s: expected T406 withheld as unknown on present check, got bindings=%+v", name, why.Bindings)
		}
		sameUnknown := false
		for _, st := range why.Bindings[0].Steps {
			if st.Op == "same" && len(st.Args) == 2 && st.Args[0] != st.Args[1] && st.Truth == query.Unknown {
				sameUnknown = true
			}
		}
		if !sameUnknown {
			t.Errorf("%s: expected same(calls, before) = unknown on distinct values, got steps=%+v", name, why.Bindings[0].Steps)
		}
	}

	for _, name := range []string{
		"test_mutually_capturing_readonly_closures_fires_t406",
		"test_readonly_closure_still_fires_t406",
		"test_stable_alias_still_fires_t406",
	} {
		d := requireDiagnostic(t, rep, name)
		if d.Checks != 1 {
			t.Errorf("%s: expected 1 modeled snapshot check, got %d", name, d.Checks)
		}
		if !hasRuleForTest(*rep, "T406", name) {
			t.Errorf("%s: expected T406 on genuinely identical alias, got %+v", name, findingsForTest(rep, name))
		}
	}
}
