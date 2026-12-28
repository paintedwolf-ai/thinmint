package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestPatchStackLifetime(t *testing.T) {
	const start = "monkeypatch.setattr(shop, 'price', Mock(return_value=7))"
	const configure = "mocker.patch('shop.price', return_value=7)"
	const local = `@pytest.fixture
def monkeypatch(monkeypatch):
    monkeypatch.setattr(shop, 'price', Mock(return_value=7))
    with pytest.MonkeyPatch.context() as inner:
        yield inner

`
	for _, tc := range []struct {
		name, provider, patch, parameter, action string
		active                                   bool
	}{
		{"independent context", "monkeypatch", start, "monkeypatch", "with monkeypatch.context() as other:\n        other.undo()", true},
		{"same fixture", "monkeypatch", start, "monkeypatch", "monkeypatch.undo()", false},
		{"still active", "monkeypatch", start, "monkeypatch", "pass", true},
		{"same mocker", "mocker", configure, "mocker", "mocker.stopall()", false},
		{"different mocker", "mocker", configure, "class_mocker", "class_mocker.stopall()", true},
		{"overridden fixture", "", local, "monkeypatch", "monkeypatch.undo()", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := tc.patch
			if tc.provider != "" {
				setup = "@pytest.fixture(autouse=True)\ndef install(" + tc.provider + "):\n    " + tc.patch + "\n    yield\n\n"
			}
			files := map[string]string{
				"shop.py":      "def price(n):\n    return n + 1\n",
				"test_shop.py": "import pytest, shop\nfrom unittest.mock import Mock\n" + setup + "def test_price(" + tc.parameter + "):\n    " + tc.action + "\n    assert shop.price(6) == 7\n",
			}
			g := lowered(t, files)
			if g.Failed() || len(g.Checks) != 1 || len(g.Unknowns) != 0 {
				t.Fatalf("checks=%d unknowns=%v", len(g.Checks), g.Unknowns)
			}
			var patch *graph.Replacement
			var call *graph.Operation
			for _, op := range g.Operations {
				if op.Replacement != nil {
					patch = op.Replacement
				}
				if op.Production && op.Target != "" {
					call = op
				}
			}
			if patch == nil || call == nil || slices.Contains(patch.Possible, call) {
				t.Fatal("expected a patch and a resolved production call")
			}
			if answered := slices.Contains(patch.Answered, call); answered != tc.active {
				t.Fatalf("patch supplied answer = %v, want %v", answered, tc.active)
			}
		})
	}
}

// Repeating undo consumes only registrations made since the preceding undo.
func TestRepeatUndo(t *testing.T) {
	const setup = "monkeypatch.setattr(shop, 'price', Mock(return_value=3))"
	const assign = "shop.price = lambda n: str(n)\n    monkeypatch.undo()\n    assert shop.price(6) == "
	const patch = "with patch('shop.price', return_value=9):\n        "
	const second = "monkeypatch.undo()\n    "
	for _, tc := range []struct{ name, body, want string }{
		{"pending write", assign + "7", "original"},
		{"later write", second + assign + "'6'", "assigned"},
		{"independent stack", second + patch + "monkeypatch.undo()\n        assert shop.price(6) == 9", "other"},
		{"new registration", second + setup + "\n    monkeypatch.undo()\n    assert shop.price(6) == 7", "original"},
		{"nested", second + patch + setup + "\n        monkeypatch.undo()\n        assert shop.price(6) == 9", "other"},
		{"reinstall", "saved = shop.price\n    " + second + "monkeypatch.setattr(shop, 'price', saved)\n    assert shop.price(6) == 3", "reinstalled"},
		{"conditional undo", "if FLAG:\n        monkeypatch.undo()\n    " + second + "assert shop.price(6) == 7", "original"},
		{"conditional", "if FLAG:\n        monkeypatch.undo()\n    " + patch + "monkeypatch.undo()\n        assert shop.price(6) > 5", "open"},
	} {
		for scope, src := range map[string]string{
			"fixture": "@pytest.fixture(autouse=True)\ndef install(monkeypatch):\n    " + setup + "\n    yield\n\ndef test_price(monkeypatch):\n    ",
			"direct":  "def test_price(monkeypatch):\n    " + setup + "\n    ",
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"shop.py":      "def price(n):\n    return n + 1\n",
					"test_shop.py": "import pytest, shop\nfrom unittest.mock import Mock, patch\nfrom settings import FLAG\n" + src + tc.body + "\n",
				})
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
					t.Fatal("missing check")
				}
				result := g.Checks[0].Operands[0]
				checked := result.Origin
				if checked == nil {
					t.Fatal("missing checked operation")
				}
				var answered *graph.Operation
				var possible bool
				for _, op := range g.Operations {
					if r := op.Replacement; r != nil {
						possible = possible || slices.Contains(r.Possible, checked)
						if slices.Contains(r.Answered, checked) {
							if answered != nil {
								t.Fatal("two patches supplied the same call")
							}
							answered = op
						}
					}
				}
				if possible != (tc.want == "open") || (answered != nil) != (tc.want == "other" || tc.want == "reinstalled") {
					t.Fatalf("replacement possible=%t answered=%t, want %s", possible, answered != nil, tc.want)
				}
				switch tc.want {
				case "original":
					if !checked.Production || checked.Target == "" {
						t.Fatal("original call was not restored")
					}
				case "assigned":
					if checked.Production || checked.Line >= g.Checks[0].Line {
						t.Fatal("lost the conversion in the assigned function")
					}
				case "reinstalled":
					if answered.Line != checked.Line-1 {
						t.Fatal("the first registration was already consumed")
					}
				case "other":
					if !slices.ContainsFunc(result.Deps, func(v *graph.Value) bool {
						return v != nil && v.Raw == "9" && v.Line == answered.Line
					}) {
						t.Fatal("answer did not come from the independent patch")
					}
				}
			})
		}
	}
}

// A saved binding may already be conditional. Neither alternative comes
// from the temporary patch, even when a later call cannot be resolved.
func TestUndoRestoresAlternatives(t *testing.T) {
	g := lowered(t, map[string]string{
		"shop.py": "def price(n):\n    return n+1\ndef left(n):\n    return n+2\ndef right(n):\n    return n+3\n",
		"test_shop.py": `import shop
from settings import FLAG
from unittest.mock import Mock

def test_price(monkeypatch):
    if FLAG:
        shop.price = shop.left
    else:
        shop.price = shop.right
    assert shop.price is not None
    monkeypatch.setattr(shop, "price", Mock(return_value=3))
    monkeypatch.undo()
    assert shop.price is not None
    assert shop.price(6) > 0
`,
	})
	if g.Failed() || len(g.Checks) != 3 {
		t.Fatal("missing checks")
	}
	prior, restored := g.Checks[0].Operands[0], g.Checks[1].Operands[0]
	if prior != restored || len(prior.Deps) != 2 {
		t.Fatal("expected both alternatives of the original binding")
	}
	call := g.Checks[2].Operands[0].Origin
	if call == nil {
		t.Fatal("missing call")
	}
	for _, op := range g.Operations {
		if r := op.Replacement; r != nil {
			if slices.Contains(r.Possible, call) || slices.Contains(r.Answered, call) {
				t.Fatal("ended patch attributed to restored call")
			}
			return
		}
	}
	t.Fatal("missing patch")
}

func TestRestoredPatchAnswers(t *testing.T) {
	const shopSrc = "def price(n):\n    return n + 1\n"
	baseline := lowered(t, map[string]string{
		"shop.py":      shopSrc,
		"test_shop.py": "import shop\ndef test_price():\n    assert shop.price(6) == 7\n",
	})
	if baseline.Failed() || len(baseline.Checks) != 1 || baseline.Checks[0].Operands[0].Origin == nil {
		t.Fatalf("missing baseline shop.price call: failed=%t checks=%d", baseline.Failed(), len(baseline.Checks))
	}
	wantPriceTarget := baseline.Checks[0].Operands[0].Origin.Target
	if wantPriceTarget == "" {
		t.Fatal("missing baseline shop.price target")
	}

	const install = "monkeypatch.setattr(shop, 'price', Mock(return_value=3))"
	const undo = "monkeypatch.undo()"
	const context = "with patch('shop.price', return_value=9):\n        "
	for _, tc := range []struct{ name, body, want string }{
		{"context restores first", install + "\n    " + context + undo, "3"},
		{"repeat after restoration", install + "\n    " + context + undo + "\n    " + undo, "3"},
		{"undo restores first", context + install + "\n    " + undo, "9"},
		{"last installed undone first", context + install + "\n        " + undo, "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"shop.py":      shopSrc,
				"test_shop.py": "import shop\nfrom unittest.mock import Mock, patch\ndef test_price(monkeypatch):\n    " + tc.body + "\n    assert shop.price(6) == " + tc.want + "\n",
			})
			if g.Failed() || len(g.Checks) != 1 || len(g.Unknowns) != 0 || len(g.Checks[0].Operands) == 0 {
				t.Fatal("expected a resolved check")
			}
			result := g.Checks[0].Operands[0]
			if result.Origin == nil || !result.Origin.Production || result.Origin.Target != wantPriceTarget {
				t.Fatalf("missing call to patched target %q: origin=%+v", wantPriceTarget, result.Origin)
			}
			patches, answeredCount := 0, 0
			hasLine4 := false
			for _, op := range g.Operations {
				if r := op.Replacement; r != nil {
					patches++
					if op.Line == 4 {
						hasLine4 = true
					}
					want := tc.want != "7" && op.Line == 4
					if slices.Contains(r.Possible, result.Origin) || slices.Contains(r.Answered, result.Origin) != want {
						t.Fatalf("wrong attribution for patch at line %d", op.Line)
					}
					if want {
						answeredCount++
						if !slices.ContainsFunc(result.Deps, func(v *graph.Value) bool {
							return v != nil && v.Line == op.Line && v.Raw == tc.want
						}) {
							t.Fatal("missing first patch's configured value")
						}
					}
				}
			}
			wantAnswered := 1
			if tc.want == "7" {
				wantAnswered = 0
			}
			if patches != 2 || !hasLine4 || answeredCount != wantAnswered {
				t.Fatalf("patches=%d hasLine4=%t answered=%d, want (2, true, %d)", patches, hasLine4, answeredCount, wantAnswered)
			}
		})
	}
}

func TestDelegatedPatchCallAttribution(t *testing.T) {
	t.Parallel()
	const ratesSrc = "def quote(n):\n    return n * 3\n"
	const pricingSrc = "from rates import quote\ndef fixed(n):\n    return 17\ndef forward(n):\n    return quote(n)\n"
	baselineQuote := lowered(t, map[string]string{
		"rates.py":      ratesSrc,
		"pricing.py":    pricingSrc,
		"test_rates.py": "import rates\ndef test_quote():\n    assert rates.quote(4) == 12\n",
	})
	baselineFixed := lowered(t, map[string]string{
		"rates.py":      ratesSrc,
		"pricing.py":    pricingSrc,
		"test_rates.py": "import pricing\ndef test_fixed():\n    assert pricing.fixed(4) == 12\n",
	})
	baselineForward := lowered(t, map[string]string{
		"rates.py":      ratesSrc,
		"pricing.py":    pricingSrc,
		"test_rates.py": "import pricing\ndef test_forward():\n    assert pricing.forward(4) == 12\n",
	})
	if baselineQuote.Failed() || len(baselineQuote.Checks) != 1 || baselineQuote.Checks[0].Operands[0].Origin == nil {
		t.Fatalf("missing baseline rates.quote call: failed=%t checks=%d", baselineQuote.Failed(), len(baselineQuote.Checks))
	}
	if baselineFixed.Failed() || len(baselineFixed.Checks) != 1 || baselineFixed.Checks[0].Operands[0].Origin == nil {
		t.Fatalf("missing baseline pricing.fixed call: failed=%t checks=%d", baselineFixed.Failed(), len(baselineFixed.Checks))
	}
	if baselineForward.Failed() || len(baselineForward.Checks) != 1 || baselineForward.Checks[0].Operands[0].Origin == nil {
		t.Fatalf("missing baseline pricing.forward call: failed=%t checks=%d", baselineForward.Failed(), len(baselineForward.Checks))
	}
	wantQuoteTarget := baselineQuote.Checks[0].Operands[0].Origin.Target
	pricingFixedTarget := baselineFixed.Checks[0].Operands[0].Origin.Target
	pricingForwardTarget := baselineForward.Checks[0].Operands[0].Origin.Target
	if wantQuoteTarget == "" || pricingFixedTarget == "" || pricingForwardTarget == "" ||
		wantQuoteTarget == pricingFixedTarget || wantQuoteTarget == pricingForwardTarget || pricingFixedTarget == pricingForwardTarget {
		t.Fatalf("baseline targets not distinct: quote=%q fixed=%q forward=%q", wantQuoteTarget, pricingFixedTarget, pricingForwardTarget)
	}

	const setup = `from unittest.mock import DEFAULT, patch
import rates, pricing
def test_quote():
    with patch("rates.quote", `
	const checks = `):
        assert rates.quote(4) == 12
    assert rates.quote(5) == 15
`
	for _, tc := range []struct {
		option      string
		answered    bool
		possible    bool
		checkTarget string // expected checked operand origin target; "" for inlined constant
	}{
		{"new=pricing.fixed", true, false, ""},
		{"wraps=rates.quote", false, true, wantQuoteTarget},
		{"side_effect=[DEFAULT], wraps=rates.quote", false, true, wantQuoteTarget},
		{"side_effect=pricing.forward", false, true, pricingForwardTarget},
		{"side_effect=lambda n: pricing.forward(n)", false, true, pricingForwardTarget},
	} {
		t.Run(tc.option, func(t *testing.T) {
			t.Parallel()
			g := lowered(t, map[string]string{
				"rates.py":      ratesSrc,
				"pricing.py":    pricingSrc,
				"test_rates.py": setup + tc.option + checks,
			})
			if len(g.Checks) != 2 || g.Failed() {
				t.Fatalf("missing checks: failed=%t checks=%d", g.Failed(), len(g.Checks))
			}
			var spies []*graph.Replacement
			var patchedQuotes []*graph.Operation
			for _, op := range g.Operations {
				if op.Replacement != nil && op.Path == "test_rates.py" && op.Line == 4 {
					spies = append(spies, op.Replacement)
				}
				if op.Path == "test_rates.py" && op.Line == 5 && op.Production && op.Target == wantQuoteTarget {
					patchedQuotes = append(patchedQuotes, op)
				}
			}
			if len(spies) != 1 {
				t.Fatalf("expected 1 patch registration at test_rates.py:4, got %d", len(spies))
			}
			if len(patchedQuotes) != 1 {
				t.Fatalf("expected 1 patched rates.quote call at test_rates.py:5, got %d", len(patchedQuotes))
			}
			spy := spies[0]
			patchedCall := patchedQuotes[0]

			// Verify exact Answered vs Possible membership on the patched rates.quote site.
			if slices.Contains(spy.Answered, patchedCall) != tc.answered {
				t.Errorf("line 5 answered=%t, want %t", slices.Contains(spy.Answered, patchedCall), tc.answered)
			}
			if slices.Contains(spy.Possible, patchedCall) != tc.possible {
				t.Errorf("line 5 possible=%t, want %t", slices.Contains(spy.Possible, patchedCall), tc.possible)
			}

			// Verify checked value provenance separately from the outer patched site.
			checked0 := g.Checks[0].Operands[0]
			if checked0 == nil {
				t.Fatal("line 5 checked operand was lost")
			}
			if tc.checkTarget == "" {
				if checked0.Kind != "number" || checked0.Raw != "17" || checked0.Path != "pricing.py" || checked0.Line != 3 {
					t.Errorf("direct new=pricing.fixed checked operand = (%q, %q, %s:%d), want inlined number 17 from pricing.py:3", checked0.Kind, checked0.Raw, checked0.Path, checked0.Line)
				}
				rhs0 := g.Checks[0].Operands[1]
				if rhs0 == nil || rhs0.Kind != "number" || rhs0.Raw != "12" || rhs0.Path != "test_rates.py" || rhs0.Line != 5 {
					t.Errorf("line 5 assertion literal = %+v, want number 12 at test_rates.py:5", rhs0)
				}
			} else {
				if checked0.Origin == nil || !checked0.Origin.Production || checked0.Origin.Target != tc.checkTarget {
					t.Errorf("line 5 checked operand origin = %+v, want production target %q", checked0.Origin, tc.checkTarget)
				}
				if tc.checkTarget == wantQuoteTarget {
					if checked0.Origin.Path != "test_rates.py" || checked0.Origin.Line != 5 {
						t.Errorf("line 5 wrapped quote origin site = %s:%d, want test_rates.py:5", checked0.Origin.Path, checked0.Origin.Line)
					}
					if len(checked0.Args) != 1 || checked0.Args[0].Raw != "4" {
						t.Errorf("line 5 wrapped quote args = %v, want [4]", checked0.Args)
					}
				}
				if tc.checkTarget == pricingForwardTarget && (slices.Contains(spy.Answered, checked0.Origin) || slices.Contains(spy.Possible, checked0.Origin)) {
					t.Errorf("delegated forward target %q must not be attributed as replaced by rates.quote patch", tc.checkTarget)
				}
			}

			restoredOperand := g.Checks[1].Operands[0]
			if restoredOperand == nil || restoredOperand.Origin == nil {
				t.Fatal("line 6 restored checked operand or origin was lost")
			}
			restoredCall := restoredOperand.Origin
			if !restoredCall.Production || restoredCall.Target != wantQuoteTarget || restoredCall.Target == pricingFixedTarget {
				t.Errorf("line 6 restored call = (production=%t target=%q), want %q (distinct from %q)", restoredCall.Production, restoredCall.Target, wantQuoteTarget, pricingFixedTarget)
			}
			if restoredCall.Path != "test_rates.py" || restoredCall.Line != 6 || restoredCall == patchedCall {
				t.Errorf("line 6 restored call site = %s:%d (same as patched=%t), want distinct test_rates.py:6", restoredCall.Path, restoredCall.Line, restoredCall == patchedCall)
			}
			if len(restoredOperand.Args) != 1 || restoredOperand.Args[0].Raw != "5" {
				t.Errorf("line 6 restored quote args = %v, want [5]", restoredOperand.Args)
			}
			if slices.Contains(spy.Answered, restoredCall) || slices.Contains(spy.Possible, restoredCall) {
				t.Error("replacement escaped its with-block to restored call at line 6")
			}
		})
	}
}
