package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A binding supplied directly runs its body. A callback can pass through
// summarized code whose calls are not available to prove a replacement.
func TestPatchedCallScope(t *testing.T) {
	const setup = `from unittest.mock import patch
import rates, pricing
from rates import quote
def test_quote():
    with patch("rates.quote", `
	const checks = `):
        assert rates.quote(4) == 12
    assert rates.quote(4) == 12
`
	for _, tc := range []struct {
		option string
		report bool
	}{
		{"return_value=12", true},
		{"wraps=rates.quote", false},
		{"new=pricing.fixed", true},
		{"new=pricing.forward", false},
		{"side_effect=pricing.forward", false},
		{"side_effect=lambda n: pricing.forward(n)", false},
		{"side_effect=lambda n: pricing.invoke(quote, n)", false},
		{"side_effect=lambda n: 12", true},
	} {
		t.Run(tc.option, func(t *testing.T) {
			files := map[string]string{
				"rates.py": "def quote(n):\n    return n * 3\n",
				"pricing.py": `from rates import quote
def fixed(n):
    return 12
def forward(n):
    return quote(n)
def invoke(f, n):
    return f(n)
`,
				"test_rates.py": setup + tc.option + checks,
			}
			r := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Workers: 1})
			if r.Run.Tests != 1 || r.Run.Checks != 2 || len(r.Run.Errors) != 0 || r.Run.Truncated != 0 {
				t.Fatalf("expected both checks in the mixed test: %+v", r.Run)
			}
			count := 0
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID != "T609" {
						continue
					}
					count++
					if f.Span.Line != 6 || len(f.Related) != 1 || f.Related[0].Line != 5 {
						t.Errorf("expected the patched call and its patch, got %+v and %+v", f.Span, f.Related)
					}
				}
			}
			if count > 1 || (count == 1) != tc.report {
				t.Errorf("report=%v, got %d replacement findings", tc.report, count)
			}
		})
	}
}
