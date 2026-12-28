package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A binding supplied directly runs its body. A callback can pass through
// summarized code whose calls are not available to prove a replacement.
func TestPatchedCallScope(t *testing.T) {
	const setup = `from unittest.mock import DEFAULT, patch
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
		{"side_effect=[12]", true},
		{"side_effect=[DEFAULT], wraps=rates.quote", false},
		{"side_effect=[12], wraps=rates.quote", false},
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
	var supplied, open, original, unresolved bool
	for _, g := range tests {
		if g.Failed() {
			return "failed"
		}
		for _, op := range g.Operations {
			// A discarded warm-up can consume a one-time answer before the checked call.
			original = original || op.Production && op.Target != "" && !op.ConfiguredReturn && checkedResult(g, op)
			if r := op.Replacement; r != nil {
				open = open || len(r.Possible) > 0
				for _, call := range r.Answered {
					if call.Production && call.Target != "" && (!call.ConfiguredReturn || checkedResult(g, call)) {
						supplied = true
					}
				}
			}
		}
		// Unknown behavior inside a resolved production call does not make
		// its binding uncertain. Check the operation that supplied an operand.
		for _, check := range g.Checks {
			for _, v := range check.Operands {
				if v != nil && v.Origin != nil && v.Origin.Unknown && v.Origin.Target == "" {
					unresolved = true
				}
			}
		}
		for _, u := range g.Unknowns {
			// An unresolved decorator can change what the test receives.
			decoration := u.Extent == graph.DeclarationExtent && u.MayExit && u.Site.Path == g.Path && u.Site.Line < g.Line
			open = open || decoration
		}
	}
	switch {
	case supplied:
		return "match"
	case original && unresolved:
		return "mixed checked bindings"
	case open || unresolved:
		return "unknown"
	case original:
		return "clear"
	default:
		return "missing call"
	}
}

func TestReplacementUncertaintyAtCheckedCall(t *testing.T) {
	for _, tc := range []struct {
		setup   string
		unknown bool
	}{
		{"monkeypatch.setattr(target, lambda n: 2)", true},
		{"monkeypatch.setenv(target,'2')", false},
		{"configure(target)", false},
	} {
		g := lowered(t, map[string]string{
			"shop.py":      "def price(n): return n * 2\n",
			"test_shop.py": "import shop\nfrom settings import target, configure\ndef test_price(monkeypatch):\n    " + tc.setup + "\n    assert shop.price(1)==2\n",
		})
		op := comparedResult(t, g, 1).Origin
		if op.Unknown != tc.unknown || (op.Target == "") != tc.unknown || op.ConfiguredReturn {
			t.Errorf("%s: checked operation %+v", tc.setup, op)
		}
	}
}

func TestIndependentCheckedBindings(t *testing.T) {
	const original = "assert shop.price(1) == 2"
	const opaque = "assert configure() == 2"
	for _, calls := range [][]string{{original, opaque}, {opaque, original}} {
		g := lowered(t, map[string]string{
			"shop.py":      "def price(n): return n * 2\n",
			"test_shop.py": "import shop\nfrom settings import configure\ndef test_price():\n    " + calls[0] + "\n    " + calls[1] + "\n",
		})
		if got := patchOutcome([]*graph.Test{g}); got != "mixed checked bindings" {
			t.Fatalf("one verdict for two bindings: %s", got)
		}
		if len(g.Checks) != len(calls) {
			t.Fatal("missing checked call")
		}
		for i, c := range g.Checks {
			op := c.Operands[0].Origin
			known := calls[i] == original
			if op == nil || op.Production != known || (op.Target != "") != known || op.Unknown == known {
				t.Errorf("%s: checked operation %+v", calls[i], op)
			}
		}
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

func checkedResult(g *graph.Test, call *graph.Operation) bool {
	for _, check := range g.Checks {
		for _, operand := range check.Operands {
			for _, result := range call.Results {
				if graph.ValueDependsOn(operand, result) {
					return true
				}
			}
		}
	}
	return false
}

func TestSpyResults(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			setup, change, want string
		}{
			{"mockReturnValueOnce", "", "clear"},
			{"mockReturnValue", "alias.mockRestore()", "clear"},
			{"mockReturnValue", "alias.mockClear()", "match"},
			{"mockReturnValue", "alias.mockReset()", "unknown"},
			{"mockReturnValue", "const owner = rates; warm(owner)", "unknown"},
			{"mockReturnValue", "const source = vi; warm(source)", "unknown"},
			{"mockReturnValue", "warm(flag ? rates : {})", "unknown"},
			{"mockReturnValue", "warm(() => rates.price(5))", "unknown"},
			{"mockReturnValue", "warm({source: vi})", "unknown"},
			{"mockReturnValue", "warm({})", "match"},
			{"mockReturnValue", "warm(other)", "match"},
			{"mockReturnValue", "alias.mockRestore(); warm(vi)", "clear"},
		} {
			t.Run(ext+"/"+tc.setup+"/"+tc.change, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: "export function price(n) { return 2 * n; }",
					"other." + ext: "export function price(n) { return 3 * n; }",
					"rates.test." + ext: `import { expect, test, vi } from "vitest";
import * as rates from "./rates";
import * as other from "./other";
import { warm, flag } from "./settings";
test("quote", () => {
  const spy = vi.spyOn(rates, "price").` + tc.setup + `(10);
  const alias = spy;
  rates.price(1);
  ` + tc.change + `;
  expect(rates.price(5)).toBe(10);
});`,
				})
				var calls []*graph.Operation
				var spy *graph.Replacement
				for _, op := range g.Operations {
					if op.Replacement != nil {
						spy = op.Replacement
					}
					if op.Production && op.Target != "" {
						calls = append(calls, op)
					}
				}
				if len(calls) != 2 || calls[0].Target != calls[1].Target || spy == nil || len(g.Checks) != 1 {
					t.Fatalf("got %d production calls, spy=%t, %d checks", len(calls), spy != nil, len(g.Checks))
				}
				for i, call := range calls {
					checked := checkedResult(g, call)
					supplied := i == 0 || tc.want == "match"
					answered, possible := slices.Contains(spy.Answered, call), slices.Contains(spy.Possible, call)
					if checked != (i == 1) || call.Discarded != (i == 0) || call.ConfiguredReturn != supplied ||
						answered != supplied || possible != (i == 1 && tc.want == "unknown") {
						t.Errorf("call %d: checked=%t discarded=%t configured=%t answered=%t possible=%t", i, checked, call.Discarded, call.ConfiguredReturn, answered, possible)
					}
				}
				if got := patchOutcome([]*graph.Test{g}); got != tc.want {
					t.Errorf("got %s, want %s", got, tc.want)
				}
			})
		}
	}
}

func TestMemberSpyBinding(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			key, read, want string
		}{
			{`"price"`, ".price", "match"},
			{`"price"`, "['price']", "match"},
			{`"tax"`, ".price", "clear"},
			{`"tax"`, "['price']", "clear"},
			{`"tax"`, ".tax", "match"},
			{`flag ? "price" : "tax"`, ".price", "unknown"},
			{`flag ? "price" : "tax"`, ".tax", "unknown"},
			{`flag ? "price" : "tax"`, ".fee", "clear"},
		} {
			t.Run(ext+"/"+tc.key+"/"+tc.read, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: `export function price(n) { return 2 * n; }
export function tax(n) { return 3 * n; }
export function fee(n) { return 4 * n; }`,
					"rates.test." + ext: `import { expect, test, vi } from "vitest";
import * as rates from "./rates";
import { flag } from "./settings";
test("quote", () => {
  vi.spyOn(rates, "price");
  vi.spyOn(rates, "tax");
  vi.spyOn(rates, "fee");
  vi.mocked(rates[` + tc.key + `]).mockReturnValue(11);
  expect(rates` + tc.read + `(5)).toBe(11);
});`,
				})
				if got := patchOutcome([]*graph.Test{g}); got != tc.want {
					t.Fatalf("got %s, want %s", got, tc.want)
				}
				var seen int
				for _, op := range g.Operations {
					if op.Production && op.Target != "" && checkedResult(g, op) {
						seen++
						if op.Unknown != (tc.want == "unknown") || op.ConfiguredReturn != (tc.want == "match") {
							t.Errorf("unknown=%t configured=%t", op.Unknown, op.ConfiguredReturn)
						}
					}
				}
				if seen != 1 {
					t.Errorf("got %d checked production results", seen)
				}
			})
		}
	}
}

func TestUnplacedModuleMember(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			from, key string
			possible  bool
		}{
			{"external/catalog", "quote", true},
			{"external/catalog", "rate", false},
			{"./legacy/catalog", "quote", false},
		} {
			t.Run(ext+"/"+tc.from+"/"+tc.key, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"catalog." + ext:        "export function quote(n) { return n * 2 }",
					"legacy/catalog." + ext: "export function quote(n) { return n * 3 }",
					"catalog.test." + ext: `import {expect, test, vi} from "vitest"
import * as current from "./catalog"
import * as source from "` + tc.from + `"
test("quote", () => {
  const target = source
  current.quote(1)
  const spy = vi.spyOn(target, "` + tc.key + `").mockReturnValue(2)
  expect(current.quote(1)).toBe(2)
  spy.mockRestore()
  current.quote(1)
})`,
				})
				var spy *graph.Replacement
				var calls []*graph.Operation
				for _, op := range g.Operations {
					if op.Replacement != nil {
						spy = op.Replacement
					}
					if op.Production && op.Target != "" {
						calls = append(calls, op)
					}
				}
				if spy == nil || len(calls) != 3 || len(spy.Answered) != 0 || len(g.Checks) != 1 {
					t.Fatalf("spy=%v, calls=%d, checks=%d", spy, len(calls), len(g.Checks))
				}
				for i, call := range calls {
					if call.Target != calls[0].Target || call.ConfiguredReturn || checkedResult(g, call) != (i == 1) ||
						slices.Contains(spy.Possible, call) != (tc.possible && i == 1) {
						t.Errorf("call %d has wrong target, answer, check or possible replacement", i)
					}
				}
			})
		}
	}
}

func TestOriginalMethodEvidence(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, extra, before string
			known               bool
		}{
			{"import alias", "", "", true},
			{"saved method", "", "const table={price:item.price}", true},
			{"sibling object", "", "other.price = changed", true},
			{"dynamic write", "", "item[key] = changed", false},
			{"aliased write", "", "const a = item; a.price = changed", false},
			{"exposed", "", "mutate(item)", false},
			{"text sibling", ", ['1'](n) { return n }", "", true},
			{"numeric sibling", ", [1](n) { return n }", "", true},
			{"duplicate property", ", ['1'](n) { return n }, [1](n) { return n }", "", false},
			{"unsupported key", ", [1.25](n) { return n }", "", false},
			{"computed", ", [key](n) { return n }", "", false},
			{"duplicate", ", price(n) { return n }", "", false},
			{"getter", ", get price() { return changed }", "", false},
			{"setter", ", set price(f) {}", "", false},
			{"receiver write", ", change() { this.price = changed }", "item.change()", false},
			{"receiver escape", ", self() { return this }", "item.self().price = changed", false},
			{"as argument", ", id(x) { return x }", "item.id(item).price = changed", false},
			{"alias argument", ", id(x) { return x }", "const a = item; item.id(a).price = changed", false},
			{"nested argument", ", id(x) { return x }", "item.id({a:item}).a.price = changed", false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: `export const rates = { price(n) { return n * 2 }` + tc.extra + ` }
export const other = {price(n) { return n * 3 }}`,
					"rates.test." + ext: `import {rates as item, other} from "./rates"
import {test, expect, vi} from "vitest"
test("price", () => {
  ` + tc.before + `;
  vi.spyOn(item, "price").mockReturnValue(10)
  expect(item.price(5)).toBe(10)
})`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("lost the assertion")
				}
				proved := false
				for _, op := range g.Operations {
					if op.Replacement != nil {
						for _, call := range op.Replacement.Answered {
							proved = proved || call.Production && call.Target != "" && call.ConfiguredReturn && checkedResult(g, call)
						}
					}
				}
				if proved != tc.known {
					t.Errorf("proved a checked answer in place of the declared method = %t", proved)
				}
			})
		}
	}
}

func TestNestedReceiverSpy(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			right, expected string
			answers         int
		}{
			{"new Store()", "3", 1},
			{"left", "7", 2},
		} {
			t.Run(ext+"/"+tc.right, func(t *testing.T) {
				g := lowered(t, map[string]string{"rates.test." + ext: `import {expect, test, vi} from "vitest"
import {Store} from "market"
test("quote", () => {
  const left = new Store()
  const right = ` + tc.right + `
  const alias = left.rates
  vi.spyOn(alias, "price").mockReturnValue(7)
  expect(left.rates.price()).toBe(7)
  expect(right.rates.price()).toBe(` + tc.expected + `)
})`})
				if g.Failed() || len(g.Checks) != 2 {
					t.Fatal("missing checks")
				}
				var spy *graph.Replacement
				for _, op := range g.Operations {
					if op.Replacement != nil {
						spy = op.Replacement
					}
				}
				if spy == nil || len(spy.Answered) != tc.answers {
					t.Fatalf("wanted %d configured answers, got %+v", tc.answers, spy)
				}
				for i, call := range spy.Answered {
					if call.Line != g.Checks[i].Line || !call.ConfiguredReturn || !checkedResult(g, call) {
						t.Errorf("answer %d did not reach its assertion", i)
					}
				}
			})
		}
	}
}
