package conformance_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestNamespaceReplacement(t *testing.T) {
	for _, tc := range []struct{ configure, use, want string }{
		{"stub(monkeypatch, shop)", "shop.price(5)", "match"},
		{"stub(monkeypatch, bag['module'])", "shop.price(5)", "match"},
		{"stub(monkeypatch, api.current())", "shop.price(5)", "match"},
		{"stub(monkeypatch, other); stub(monkeypatch, api.current())", "shop.price(5)", "unknown"},
		{"stub(monkeypatch, other); stub(monkeypatch, shop)", "shop.price(5)", "match"},
		{"stub(monkeypatch, identity(shop))", "shop.price(5)", "match"},
		{"stub(monkeypatch, shop.Market)", "shop.Market.price(5)", "match"},
		{"stub(monkeypatch, other)", "shop.price(5)", "clear"},
		{"stub(monkeypatch, shop); monkeypatch.undo()", "shop.price(5)", "clear"},
		{"stub(monkeypatch, shop if flag else other)", "shop.price(5)", "unknown"},
		{"monkeypatch.setattr(shop, 'price', lambda n: 6)", "read(shop)", "match"},
	} {
		t.Run(tc.configure, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"api.py":   "import shop\ndef current(): return shop\n",
				"shop.py":  "def price(x): return x+1\nclass Market:\n    @staticmethod\n    def price(x): return x+1\n",
				"other.py": "def price(x): return x+1\n",
				"test_shop.py": `import shop, other, pytest, api
from settings import flag
def stub(monkeypatch, target):
    monkeypatch.setattr(target, 'price', lambda n: 6)
def read(target):
    return target.price(5)
def identity(owner):
    return owner
@pytest.fixture
def bag():
    return {'module': shop}
def test_quote(monkeypatch, bag):
    ` + tc.configure + `
    assert ` + tc.use + ` == 6
`,
			})
			if got := patchOutcome([]*graph.Test{g}); got != tc.want || len(g.Checks) != 1 {
				t.Fatalf("got %s with %d checks, want %s", got, len(g.Checks), tc.want)
			}
		})
	}
}

func TestSpyThroughHelper(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct{ configure, use, want string }{
			{"stub(shop)", "check(shop)", "match"},
			{"stub(shop)", "expect(shop.price(5)).toBe(6)", "match"},
			{"stub(identity(shop))", "expect(shop.price(5)).toBe(6)", "match"},
			{`vi.spyOn(shop, "price").mockReturnValue(6)`, "check(shop)", "match"},
			{"stub(other)", "expect(shop.price(5)).toBe(6)", "clear"},
			{"const spy=stub(shop); spy.mockRestore()", "expect(shop.price(5)).toBe(6)", "clear"},
			{"stub(flag ? shop : shop)", "expect(shop.price(5)).toBe(6)", "match"},
			{"stub(identity(flag ? shop : other))", "expect(shop.price(5)).toBe(6)", "unknown"},
			{"stub(flag ? shop : other)", "expect(shop.price(5)).toBe(6)", "unknown"},
		} {
			t.Run(ext+"/"+tc.configure+"/"+tc.use, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"shop." + ext:  "export function price(n){ return n+1 }",
					"other." + ext: "export function price(n){ return n+1 }",
					"shop.test." + ext: `import { test, expect, vi } from "vitest";
import * as shop from "./shop";
import * as other from "./other";
import {flag} from "settings";
function identity(x){return x}
function stub(target){ return vi.spyOn(target,"price").mockReturnValue(6) }
function check(target){ expect(target.price(5)).toBe(6) }
test("quote",()=>{
 ` + tc.configure + `;
 ` + tc.use + `;
});`,
				})
				if got := patchOutcome([]*graph.Test{g}); got != tc.want || len(g.Checks) != 1 {
					t.Fatalf("got %s with %d checks, want %s", got, len(g.Checks), tc.want)
				}
				op := g.Checks[0].Operands[0].Origin
				if op == nil || op.Unknown != (tc.want == "unknown") || op.ConfiguredReturn != (tc.want == "match") || (op.Target != "") != (tc.want != "unknown") {
					t.Fatalf("checked call %+v", op)
				}
			})
		}
	}
}

func TestHelperReplacesOneReceiver(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, create := range []struct {
			left, right       string
			unresolvedSibling bool
		}{
			{"{price(n){return n+1}}", "{price(n){return n+1}}", false},
			{"new Store()", "new Store()", false},
			{"A", "B", false},
			{"identity(A)", "identity(B)", true},
			{"makeStore()", "makeStore()", true},
		} {
			for _, tc := range []struct{ read, want string }{{"left", "7"}, {"right", "6"}} {
				t.Run(ext+"/"+create.left+"/"+tc.read, func(t *testing.T) {
					g := lowered(t, map[string]string{"store.test." + ext: `import {test,expect,vi} from "vitest";
class Store {price(n){return n+1}}
class A {static price(n){return n+1}}
class B {static price(n){return n+1}}
function identity(x){return x}
function makeStore(){ class Factory {static price(n){return n+1}}; return Factory }
function stub(owner){ vi.spyOn(owner,"price").mockReturnValue(7) }
test("quote",()=>{
 const left=` + create.left + `;
 const right=` + create.right + `;
 stub(left);
 expect(` + tc.read + `.price(5)).toBe(` + tc.want + `);
});`})
					if g.Failed() || len(g.Checks) != 1 {
						t.Fatal("missing checked use")
					}
					var replacement *graph.Replacement
					for _, op := range g.Operations {
						if op.Replacement != nil {
							replacement = op.Replacement
						}
					}
					if tc.read == "right" && create.unresolvedSibling {
						// The second class is unpatched. Its indirect call can
						// still run the spy if the method body isn't resolved.
						op := g.Checks[0].Operands[0].Origin
						if op == nil || !op.Unknown || op.ConfiguredReturn || replacement == nil || len(replacement.Answered) != 0 || len(replacement.Possible) != 1 || replacement.Possible[0] != op {
							t.Fatalf("indirect call %+v replacement %+v", op, replacement)
						}
						return
					}
					if replacement == nil || len(replacement.Possible) != 0 {
						t.Fatalf("expected definite installation, got %+v", replacement)
					}
					if tc.read == "left" {
						if len(replacement.Answered) != 1 || !checkedResult(g, replacement.Answered[0]) {
							t.Fatal("the configured answer did not reach the assertion")
						}
					} else if len(replacement.Answered) != 0 {
						t.Fatal("a separate receiver used the replacement")
					}
				})
			}
		}
	}
}

func TestReadBeforeNamespaceSpy(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, setup := range []string{"", "stub(shop)"} {
			t.Run(ext+"/"+setup, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"shop." + ext: "export function price(n){return n+1}",
					"shop.test." + ext: `import {test,expect,vi} from "vitest";
import * as shop from "./shop";
function stub(target){vi.spyOn(target,"price").mockReturnValue(6)}
function check(target){expect(target.price(5)).toBe(6)}
test("quote",()=>{
 check(shop);
 ` + setup + `;
 expect(shop.price(5)).toBe(6);
});`})
				if g.Failed() || len(g.Checks) != 2 {
					t.Fatal("expected both checks")
				}
				op := g.Checks[1].Operands[0].Origin
				if op == nil || !op.Production || op.Target == "" || op.Unknown || op.ConfiguredReturn != (setup != "") {
					t.Fatalf("direct use after helper read: %+v", op)
				}
			})
		}
	}
}

func TestReplacementOwnsItsMembers(t *testing.T) {
	for _, setup := range []string{"pass", "app.rates.price(2)"} {
		for _, tc := range []struct {
			replacement, setup string
			nested             bool
		}{
			{"", "fake.price.return_value=9", false},
			{"", "app.rates.price.return_value=9", false},
			{", new=MagicMock()", "fake.price.return_value=9", false},
			{"", "monkeypatch.setattr(fake, 'price', lambda n: 9)", true},
		} {
			t.Run(setup+"/"+tc.replacement+tc.setup, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"app.py":   "import rates\n",
					"rates.py": "def price(n): return n*2\n",
					"test_quote.py": `import app, rates
from unittest.mock import MagicMock, patch
def test_quote(monkeypatch):
    ` + setup + `
    with patch("app.rates"` + tc.replacement + `) as fake:
        ` + tc.setup + `
        assert app.rates.price(2)==9
    assert rates.price(2)==4
`,
				})
				if g.Failed() || len(g.Checks) != 2 {
					t.Fatal("expected both uses")
				}
				fake := g.Checks[0].Operands[0].Origin
				actual := g.Checks[1].Operands[0].Origin
				if tc.nested {
					var answers []*graph.Operation
					for _, op := range g.Operations {
						if r := op.Replacement; r != nil {
							answers = append(answers, r.Answered...)
						}
					}
					if len(answers) != 1 || answers[0].Production || answers[0].Line != 7 {
						t.Fatalf("expected just the nested use, got %v", answers)
					}
				} else if fake == nil || fake.Production || !fake.ConfiguredReturn || fake.Target != "" {
					t.Errorf("use of replacement %+v", fake)
				}
				if actual == nil || !actual.Production || actual.ConfiguredReturn || actual.Target == "" || actual.Unknown {
					t.Errorf("use after scope %+v", actual)
				}
			})
		}
	}
}

func TestClassPatchThroughUnprovenDecorator(t *testing.T) {
	for _, tc := range []struct{ decorator, want string }{
		{"", "match"},
		{"@dataclasses.dataclass", "unknown"},
		{"@attrs.define", "unknown"},
	} {
		for _, patch := range []string{"patch('config.Config.load',return_value=6)", "patch.object(Config,'load',return_value=6)"} {
			t.Run(tc.decorator+"/"+patch, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"config.py": "import dataclasses, attrs\n" + tc.decorator + `
class Config:
    @staticmethod
    def load(): return 5
`,
					"test_config.py": `from unittest.mock import patch
from config import Config
def test_load():
    with ` + patch + `:
        assert Config.load()==6
`,
				})
				if got := patchOutcome([]*graph.Test{g}); got != tc.want || len(g.Checks) != 1 {
					t.Fatalf("got %s, want %s", got, tc.want)
				}
				if tc.want == "unknown" {
					op := g.Checks[0].Operands[0].Origin
					if op == nil || !op.Unknown || op.Production || op.Target != "" {
						t.Fatalf("unproved decorated class selected %+v", op)
					}
				}
			})
		}
	}
}

func TestReplacementThroughInjectedReceiver(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			setup, change, read, want string
			answered, possible        int
		}{
			{"", "", "service.load()", "configured", 1, 0},
			{"const alias=service;", "", "alias.load()", "configured", 1, 0},
			{"const load=rates.load;", "", "load()", "original", 0, 0},
			{"", "const load=rates.load;", "load()", "unknown", 0, 1},
			{"", "const load=rates['load'];", "load()", "unknown", 0, 1},
			{"", "const load=rates.load;spy.mockRestore();", "load()", "unknown", 0, 1},
			{"", "const price=rates.price;", "price()", "original", 0, 0},
			{"", "", "rates.price()", "original", 0, 0},
			{"", "", "rates.load()", "unknown", 0, 1},
			{"", "spy.mockRestore();", "rates.load()", "original", 0, 0},
			{"", "if(flag)spy.mockRestore();", "rates.load()", "unknown", 0, 1},
			{"", "const other=jest.spyOn(rates,'load').mockReturnValue(7);", "service.load()", "unknown", 0, 2},
			{"", "const other=jest.spyOn(rates,'load').mockReturnValue(7);other.mockRestore();", "service.load()", "unknown", 0, 1},
			{"", "const other=jest.spyOn(rates,'load').mockReturnValue(7);spy.mockRestore();", "rates.load()", "uncertain production", 0, 1},
			{"", "const other=jest.spyOn(service,'load').mockReturnValue(7);other.mockRestore();", "service.load()", "unknown", 0, 1},
			{"service=new rates.Store();", "const other=jest.spyOn(rates,'load').mockReturnValue(7);other.mockRestore();", "service.load()", "configured", 1, 0},
		} {
			t.Run(ext+"/"+tc.setup+tc.change+tc.read, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 5}\nexport function price(){return 5}\nexport class Store {load(){return 5}}",
					"rates.test." + ext: `import {beforeEach, test, expect, jest} from "@jest/globals";
import {TestBed, PriceService, flag} from "settings";
import * as rates from "./rates";
let service;
beforeEach(()=>{service=TestBed.inject(PriceService)});
test("quote",()=>{
 ` + tc.setup + `
 const spy=jest.spyOn(service,"load").mockReturnValue(5);
 ` + tc.change + `
 expect(` + tc.read + `).toBe(5);
});`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing checked use")
				}
				got := g.Checks[0].Operands[0].Origin
				// Restoring a possible alias can change what answers without
				// changing the known production binding that was called.
				production := tc.want == "original" || tc.want == "uncertain production"
				unknown := tc.want == "unknown" || tc.want == "uncertain production"
				if got == nil || got.Unknown != unknown || got.Production != production || (got.Target != "") != production || got.ConfiguredReturn != (tc.want == "configured") {
					t.Fatalf("checked call %+v", got)
				}
				answered, possible, spies := 0, 0, 0
				for _, op := range g.Operations {
					if r := op.Replacement; r != nil {
						spies++
						for _, call := range r.Answered {
							if call == got {
								answered++
							}
						}
						for _, call := range r.Possible {
							if call == got {
								if tc.want == "uncertain production" && spies != 2 {
									t.Fatal("restored spy remained a candidate")
								}
								possible++
							}
						}
					}
				}
				if answered != tc.answered || possible != tc.possible {
					t.Fatalf("checked call answered=%d possible=%d", answered, possible)
				}
			})
		}
	}
}

func TestConfigureThroughSelection(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			change, read, want string
			possible           int
		}{
			{"rates.load.mockReturnValue(8)", "b()", "", 0},
			{"rates.load.mockReturnValueOnce(8)", "b()", "", 0},
			{"service.load.mockReturnValue(8)", "b()", "", 0},
			{"const f=rates.load;f.mockReturnValue(8)", "b()", "", 0},
			{"const f=rates.load;f.mockRestore()", "b()", "", 0},
			{"let f=b;if(flag)f=rates.load", "f()", "", 2},
			{"let f=b;if(flag)f=rates.load;f.mockReturnValue(8)", "b()", "", 0},
			{"b.mockReturnValue(8)", "b()", "8", 0},
			{"jest.spyOn(rates,'price').mockReturnValue(8)", "b()", "7", 0},
			{"", "b()", "7", 0},
		} {
			t.Run(ext+"/"+tc.change, func(t *testing.T) {
				g := lowered(t, map[string]string{"rates." + ext: "export function load(){return 1}\nexport function price(){return 2}", "rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {inject,flag} from 'settings'
test('load',()=>{
 const service=inject()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 ` + tc.change + `
 expect(` + tc.read + `).toBeDefined()
})
`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing checked use")
				}
				v := g.Checks[0].Operands[0]
				op := v.Origin
				if op == nil || op.Unknown != (tc.want == "") || op.ConfiguredReturn != (tc.want != "") || op.Production {
					t.Fatalf("checked call %+v", op)
				}
				if tc.want != "" && (len(v.Deps) != 1 || v.Deps[0].Raw != tc.want) {
					t.Fatalf("answer %v, want %s", v.Deps, tc.want)
				}
				count := 0
				for _, spy := range g.Operations {
					if r := spy.Replacement; r != nil {
						for _, possible := range r.Possible {
							if possible == op {
								count++
							}
						}
					}
				}
				if count != tc.possible {
					t.Fatalf("%d candidates, want %d", count, tc.possible)
				}
			})
		}
	}
}

func TestClearThroughSelection(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			clear    string
			retained bool
		}{
			{"rates.load.mockClear()", false},
			{"b.mockClear()", false},
			{"rates.price.mockClear()", true},
			{"", true},
		} {
			t.Run(ext+"/"+tc.clear, func(t *testing.T) {
				g := lowered(t, map[string]string{"rates." + ext: "export function load(){return 1}\nexport function price(){return 2}", "rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {inject} from 'settings'
test('load',()=>{
 jest.spyOn(inject(),'load')
 jest.spyOn(rates,'price')
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 b()
 ` + tc.clear + `
 b()
 expect(b).toHaveBeenCalledTimes(1)
})`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing interaction")
				}
				n := 0
				for _, op := range g.Operations {
					if op.ConfiguredReturn {
						n++
						if checkedResult(g, op) != (n == 2 || tc.retained) {
							t.Fatalf("call %d has wrong recorded status: %+v", n, op)
						}
					}
				}
				if n != 2 {
					t.Fatalf("configured calls %d", n)
				}
			})
		}
	}
}
