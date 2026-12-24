package conformance_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
		option   string
		answered bool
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
			g := lowered(t, files)
			if len(g.Checks) != 2 || g.Failed() {
				t.Fatal("missing checks")
			}
			var answered, restored bool
			for _, op := range g.Operations {
				if op.Line == 7 && op.Production && op.Target != "" {
					restored = true
				}
				if op.Replacement == nil {
					continue
				}
				for _, call := range op.Replacement.Answered {
					if op.Line != 5 || call.Line != 6 || !call.Production {
						t.Fatalf("unexpected patch at %v for %v", op.Span, call.Span)
					}
					answered = true
				}
				for _, call := range op.Replacement.Possible {
					if call.Line == 7 {
						t.Fatal("replacement escapes its block")
					}
				}
			}
			if !restored || answered != tc.answered {
				t.Fatalf("answered=%t restored=%t", answered, restored)
			}
		})
	}
}

// Patch fixtures exercise the graph directly. A replacement can supply
// a result, delegate to the original, or leave that choice unresolved.
func TestPatchBindings(t *testing.T) {
	for _, o := range loadPairs(t, "patches") {
		for _, p := range o.Pairs {
			if !finished[p.Surface] {
				continue
			}
			for name, c := range p.cases() {
				t.Run(o.file+"/"+p.Surface+"/"+name, func(t *testing.T) {
					r, err := readCore(c.files)
					if err != nil {
						t.Fatal(err)
					}
					if why := c.judge(patchOutcome(r.all()), ""); why != "" {
						t.Errorf("%s: %s (%s)", o.Obligation, why, r.reasons())
					}
				})
			}
		}
	}
}

func patchOutcome(tests []*graph.Test) string {
	var supplied, open, original bool
	for _, g := range tests {
		if g.Failed() {
			return "failed"
		}
		for _, op := range g.Operations {
			original = original || op.Production && op.Target != ""
			if r := op.Replacement; r != nil {
				open = open || len(r.Possible) > 0
				for _, call := range r.Answered {
					supplied = supplied || call.Production && call.Target != ""
				}
			}
		}
		for _, u := range g.Unknowns {
			// An unresolved decorator can change what the test receives.
			decoration := u.Extent == graph.DeclarationExtent && u.MayExit && u.Site.Path == g.Path && u.Site.Line < g.Line
			open = open || u.MayReplace || decoration
		}
	}
	switch {
	case supplied:
		return "match"
	case open:
		return "unknown"
	case original:
		return "clear"
	default:
		return "missing call"
	}
}

func TestPatchAcrossModuleRoots(t *testing.T) {
	for _, tc := range []struct {
		target, want string
		after        bool
	}{
		{"shop.price", "match", false},
		{"src.shop.price", "unknown", false},
		{"src.shop.load", "clear", false},
		{"src.shop.price", "clear", true},
	} {
		indent := "        "
		if tc.after {
			indent = "        pass\n    "
		}
		files := map[string]string{
			"shop.py":      "def price(n):\n    return n * 2\n",
			"test_shop.py": "import shop\nfrom unittest.mock import patch\n\ndef test_value():\n    with patch('" + tc.target + "', return_value=2):\n" + indent + "assert shop.price(1) == 2\n",
		}
		g := lowered(t, files)
		if got := patchOutcome([]*graph.Test{g}); got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
	}
}
