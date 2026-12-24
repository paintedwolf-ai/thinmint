package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRC08WitnessCausesAndTextOutput(t *testing.T) {
	t.Run("T405 un-awaited coroutine names its cause", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"app.py":      "async def fetch_total(x):\n    return x + 1\n",
			"test_app.py": "from app import fetch_total\n\ndef test_coro():\n    assert fetch_total(1)\n",
		})
		if !hasRule(r, "T405") {
			t.Fatalf("expected T405, got groups=%d", len(r.Groups))
		}
		var found bool
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" && f.Witness != nil && strings.Contains(f.Witness.Value, "coroutine") {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected T405 witness to name un-awaited coroutine, got %+v", r.Groups)
		}
	})

	t.Run("T703 length-only check shows concrete alternative", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"app.py":      "def normalize(xs):\n    return [x for x in xs]\n",
			"test_app.py": "from app import normalize\n\ndef test_len():\n    assert len(normalize(['B', 'a'])) == 2\n",
		})
		if !hasRule(r, "T703") {
			t.Fatalf("expected T703, got groups=%d", len(r.Groups))
		}
		var found bool
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" && f.Witness != nil && strings.Contains(f.Witness.Value, `["", ""]`) {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected T703 witness to include [\"\", \"\"], got %+v", r.Groups)
		}
	})

	t.Run("default text output shows risk instead of default scope boilerplate", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"app.py":      "def compute(x):\n    return x + 1\n",
			"test_app.py": "from app import compute\n\ndef test_exec():\n    compute(1)\n",
		})
		var buf bytes.Buffer
		writeText(&buf, r, false, nil)
		out := buf.String()
		if strings.Contains(out, "Scope limited to the matched graph relations.") {
			t.Fatalf("default text output should not print scope boilerplate:\n%s", out)
		}
		if !strings.Contains(out, "returns without throwing") && !strings.Contains(out, "return without throwing") {
			t.Fatalf("default text output should include the rule risk sentence:\n%s", out)
		}
	})
}
