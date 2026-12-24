package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// TestEscapedNonlocalT406Controls verifies that escaped closures (both direct
// and transitive wrappers) that rebind a nonlocal variable invalidate prior
// snapshots across subsequent calls, while read-only closures and stable aliases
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
	} {
		if hasRuleForTest(*rep, "T406", name) {
			t.Errorf("%s: unexpected T406 false positive across escaped nonlocal writer, got %+v", name, findingsForTest(rep, name))
		}
	}

	for _, name := range []string{
		"test_readonly_closure_still_fires_t406",
		"test_stable_alias_still_fires_t406",
	} {
		if !hasRuleForTest(*rep, "T406", name) {
			t.Errorf("%s: expected T406 on genuinely identical alias, got %+v", name, findingsForTest(rep, name))
		}
	}
}
