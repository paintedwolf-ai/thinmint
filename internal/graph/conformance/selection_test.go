package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestSavedNamespaceSelection(t *testing.T) {
	for _, tc := range []struct {
		setup, read        string
		restored, original bool
	}{
		{"", "app.rates.price(2)", false, false},
		{"alias=app.rates", "alias.price(2)", false, false},
		{"selected=app.rates.price", "selected(2)", false, false},
		{"selected=app.rates.price", "selected(2)", true, false},
		{"alias=app.rates", "alias.price(2)", true, false},
		{"if flag:\n            selected=app.rates.price\n        else:\n            selected=app.rates.price", "selected(2)", true, false},
		{"if flag:\n            before=app.rates.price", "before(2)", true, false},
		{"", "earlier.price(2)", false, true},
		{"", "before(2)", false, true},
		{"", "rates.price(2)", false, true},
		{"", "app.rates.price(2)", true, true},
	} {
		t.Run(tc.setup+"/"+tc.read, func(t *testing.T) {
			indent := "        "
			if tc.restored {
				indent = "    "
			}
			want := "9"
			if tc.original {
				want = "4"
			}
			g := lowered(t, map[string]string{
				"rates.py": "def price(n):return n*2\n",
				"app.py":   "import rates\n",
				"test_quote.py": `import app, rates
from settings import flag
from types import SimpleNamespace
from unittest.mock import patch
def test_quote():
    earlier=app.rates
    before=app.rates.price
    with patch("app.rates", new=SimpleNamespace(price=lambda n:9)):
        pass
        ` + tc.setup + "\n" + indent + "assert " + tc.read + " == " + want + "\n",
			})
			if g.Failed() || len(g.Checks) != 1 {
				t.Fatal("missing checked call")
			}
			op := g.Checks[0].Operands[0].Origin
			if op == nil || op.Production != tc.original || op.Unknown == tc.original || (op.Target != "") != tc.original || op.ConfiguredReturn {
				t.Fatalf("checked call %+v", op)
			}
		})
	}
}

func TestSubstituteMembers(t *testing.T) {
	for _, tc := range []struct {
		body  string
		known bool
	}{
		{"def price(self,n):return 9", true},
		{"price=Mock(return_value=9)", false},
		{"def __getattr__(self,key):return lambda n:9", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := lowered(t, map[string]string{"rates.py": "def price(n):return n*2\n", "app.py": "import rates\n", "test_quote.py": `import app
from unittest.mock import patch,Mock
class Substitute:
    ` + tc.body + `
def test_quote():
    with patch("app.rates", new=Substitute()):
        assert app.rates.price(2)==9
`})
			if g.Failed() || len(g.Checks) != 1 {
				t.Fatal("missing checked call")
			}
			op := g.Checks[0].Operands[0].Origin
			if op == nil || op.Production || op.Unknown == tc.known || (op.Target != "") != tc.known {
				t.Fatalf("substitute %+v", op)
			}
		})
	}
}

func TestDestructuredNamespace(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			setup, read          string
			original, configured bool
		}{
			{"jest.spyOn(rates,'price').mockReturnValue(9)", "const {price}=rates;expect(price(2)).toBe(9)", false, true},
			{"jest.spyOn(rates,'price').mockReturnValue(9)", "expect(before(2)).toBe(4)", true, false},
			{"const spy=jest.spyOn(rates,'price').mockReturnValue(9);spy.mockRestore()", "const {price}=rates;expect(price(2)).toBe(4)", true, false},
			{"jest.replaceProperty(app,'rates',fake)", "const {price}=app.rates;expect(price(2)).toBe(9)", false, false},
			{"jest.replaceProperty(app,'rates',fake)", "expect(before(2)).toBe(4)", true, false},
			{"jest.replaceProperty(app,'rates',{price:fake})", "expect(app.rates.price(2)).toBe(9)", false, false},
			{"jest.replaceProperty(app,'rates',{price:fake})", "const {price}=app.rates;expect(price(2)).toBe(9)", false, false},
			{"const handle=jest.replaceProperty(app,'rates',{price:fake});const saved=app.rates.price;handle.restore()", "expect(saved(2)).toBe(9)", false, false},
			{"const handle=jest.replaceProperty(app,'rates',{price:fake});handle.restore()", "expect(app.rates.price(2)).toBe(4)", true, false},
		} {
			t.Run(ext+"/"+tc.setup+tc.read, func(t *testing.T) {
				g := lowered(t, map[string]string{"rates." + ext: "export function price(n){return n*2}", "app." + ext: "import * as rates from './rates';export {rates}", "rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import * as app from './app'
import {fake} from 'settings'
test('quote',()=>{
 const {price:before}=rates
 ` + tc.setup + `
 ` + tc.read + `
})`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing checked call")
				}
				op := g.Checks[0].Operands[0].Origin
				if op == nil || op.Production != tc.original || op.ConfiguredReturn != tc.configured || op.Unknown == (tc.original || tc.configured) {
					t.Fatalf("selected call %+v", op)
				}
			})
		}
	}
}

func TestOrdinaryPatternReads(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, first := range []string{"const {status:first}=reply", "const first=reply.status", "const first=reply['status']"} {
			t.Run(ext+"/"+first, func(t *testing.T) {
				g := lowered(t, map[string]string{"quote.test." + ext: `import {test,expect} from '@jest/globals'
import {fetchQuote} from 'settings'
test('status',async ()=>{
 const reply=await fetchQuote()
 ` + first + `
 const {status:second}=reply
 expect(first).toBeGreaterThan(0)
 expect(second).toBeGreaterThan(0)
 expect(reply.status).toBeGreaterThan(0)
})
`})
				if g.Failed() || len(g.Checks) != 3 {
					t.Fatal("missing status checks")
				}
				v := g.Checks[0].Operands[0]
				for _, c := range g.Checks {
					if got := c.Operands[0]; got != v || got.Unknown {
						t.Fatalf("reads should share a known field: %p %p unknown=%t", v, got, got.Unknown)
					}
				}
			})
		}
	}
}

func TestConfigureThroughJoinedKeySelection(t *testing.T) {
	const ratesSrc = "export function load(){return 1}\nexport function price(){return 2}\nexport function save(){return 3}\nexport class Local{ load(){return 4} }\n"
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, change, read, want string
		}{
			{"joined_key_open_alias", "let k='load';if(flag)k='price';rates[k].mockReturnValue(8)", "a()", ""},
			{"joined_key_direct_slot", "let k='load';if(flag)k='price';rates[k].mockReturnValue(8)", "b()", ""},
			{"joined_key_unrelated_key", "let k='load';if(flag)k='price';rates[k].mockReturnValue(8)", "s()", "6"},
			{"joined_key_unrelated_receiver", "let k='load';if(flag)k='price';rates[k].mockReturnValue(8)", "l()", "9"},
			{"unrelated_joined_keys", "let k='price';if(flag)k='save';rates[k].mockReturnValue(8)", "a()", "5"},
			{"literal_load_open_alias", "rates.load.mockReturnValue(8)", "a()", ""},
			{"no_change_control", "", "a()", "5"},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: ratesSrc,
					"rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {inject,flag} from 'settings'
test('load',()=>{
 const service=inject()
 const local=new rates.Local()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const s=jest.spyOn(service,'save').mockReturnValue(6)
 const l=jest.spyOn(local,'load').mockReturnValue(9)
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 jest.spyOn(rates,'price')
 jest.spyOn(rates,'save')
 ` + tc.change + `
 expect(` + tc.read + `).toBeDefined()
})
`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing checked use")
				}
				v := g.Checks[0].Operands[0]
				op := v.Origin
				if op == nil || op.Unknown != (tc.want == "") || op.ConfiguredReturn != (tc.want != "") || op.Production {
					t.Fatalf("checked call %+v, want=%q", op, tc.want)
				}
				if tc.want != "" && (len(v.Deps) != 1 || v.Deps[0].Raw != tc.want) {
					t.Fatalf("answer %v, want %s", v.Deps, tc.want)
				}
			})
		}
	}
}

func TestClearThroughJoinedKeySelection(t *testing.T) {
	const ratesSrc = "export function load(){return 1}\nexport function price(){return 2}\nexport function save(){return 3}\nexport class Local{ load(){return 4} }\n"
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, target, clear string
			retained            bool
		}{
			{"joined_key_open_alias", "a", "let k='load';if(flag)k='price';rates[k].mockClear()", false},
			{"joined_key_unrelated_key", "s", "let k='load';if(flag)k='price';rates[k].mockClear()", true},
			{"joined_key_unrelated_receiver", "l", "let k='load';if(flag)k='price';rates[k].mockClear()", true},
			{"unrelated_joined_keys", "a", "let k='price';if(flag)k='save';rates[k].mockClear()", true},
			{"literal_load_open_alias", "a", "rates.load.mockClear()", false},
			{"no_clear_control", "a", "", true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: ratesSrc,
					"rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {inject,flag} from 'settings'
test('load',()=>{
 const service=inject()
 const local=new rates.Local()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const s=jest.spyOn(service,'save').mockReturnValue(6)
 const l=jest.spyOn(local,'load').mockReturnValue(9)
 jest.spyOn(rates,'load')
 jest.spyOn(rates,'price')
 jest.spyOn(rates,'save')
 ` + tc.target + `()
 ` + tc.clear + `
 ` + tc.target + `()
 expect(` + tc.target + `).toHaveBeenCalledTimes(1)
})
`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing interaction")
				}
				n := 0
				for _, op := range g.Operations {
					if op.Name == tc.target {
						n++
						if checkedResult(g, op) != (n == 2 || tc.retained) {
							t.Fatalf("call %d has wrong recorded status: %+v (retained=%v)", n, op, tc.retained)
						}
					}
				}
				if n != 2 {
					t.Fatalf("target calls %d, want 2", n)
				}
			})
		}
	}
}

func TestOpaqueEscapeSpyInteractionUncertainty(t *testing.T) {
	const extSrc = "export function mutate(x) { return extCall(x); }\n"
	const ratesSrc = "export function load(){return 1}\nexport function price(){return 2}\nexport function save(){return 3}\n"
	checkHasUnknownDep := func(c *graph.Check) bool {
		if c == nil || len(c.Operands) == 0 || c.Operands[0] == nil {
			return false
		}
		return slices.ContainsFunc(c.Operands[0].Deps, func(d *graph.Value) bool { return d != nil && d.Unknown })
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name            string
			body            string
			target          string
			preRetained     bool
			wantDepUnknown  bool
			wantTestUnknown bool
		}{
			{
				name: "direct_definite_spyOn_opaque_escape",
				body: `const b = jest.spyOn(rates, 'price').mockReturnValue(5)
 b()
 mutate(b)
 b()
 expect(b).toHaveBeenCalledTimes(1)`,
				target:          "b",
				preRetained:     false,
				wantDepUnknown:  true,
				wantTestUnknown: true,
			},
			{
				name: "direct_definite_spyOn_explicit_clear",
				body: `const b = jest.spyOn(rates, 'price').mockReturnValue(5)
 b()
 b.mockClear()
 b()
 expect(b).toHaveBeenCalledTimes(1)`,
				target:          "b",
				preRetained:     false,
				wantDepUnknown:  true,
				wantTestUnknown: false,
			},
			{
				name: "direct_definite_spyOn_unrelated_escape",
				body: `const b = jest.spyOn(rates, 'price').mockReturnValue(5)
 const other = jest.spyOn(rates, 'save').mockReturnValue(9)
 b()
 mutate(other)
 b()
 expect(b).toHaveBeenCalledTimes(1)`,
				target:          "b",
				preRetained:     true,
				wantDepUnknown:  true, // impure mutate() may invoke module spy, while pre-escape b() stays retained
				wantTestUnknown: false,
			},
			{
				name: "joined_saved_key_price_checked",
				body: `jest.spyOn(rates, 'load').mockReturnValue(1)
 const p = jest.spyOn(rates, 'price').mockReturnValue(2)
 jest.spyOn(rates, 'save').mockReturnValue(3)
 let k = 'load'
 if (flag) k = 'price'
 const saved = rates[k]
 p()
 mutate(saved)
 p()
 expect(p).toHaveBeenCalledTimes(1)`,
				target:          "p",
				preRetained:     false,
				wantDepUnknown:  true,
				wantTestUnknown: true,
			},
			{
				name: "joined_saved_key_unrelated_sibling_preserved",
				body: `jest.spyOn(rates, 'load').mockReturnValue(1)
 jest.spyOn(rates, 'price').mockReturnValue(2)
 const s = jest.spyOn(rates, 'save').mockReturnValue(3)
 let k = 'load'
 if (flag) k = 'price'
 const saved = rates[k]
 s()
 mutate(saved)
 s()
 expect(s).toHaveBeenCalledTimes(1)`,
				target:          "s",
				preRetained:     true,
				wantDepUnknown:  true, // impure mutate() may invoke module spy, while pre-escape s() stays retained
				wantTestUnknown: false,
			},
			{
				name: "cyclic_container_escape_terminates",
				body: `const b = jest.spyOn(rates, 'price').mockReturnValue(5)
 const box = { spy: b, self: null }
 box.self = box
 b()
 mutate(box)
 b()
 expect(b).toHaveBeenCalledTimes(1)`,
				target:          "b",
				preRetained:     false,
				wantDepUnknown:  true,
				wantTestUnknown: true,
			},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"ext." + ext:   extSrc,
					"rates." + ext: ratesSrc,
					"spy.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {mutate} from './ext'
import {flag} from 'settings'
test('escape',()=>{
 ` + tc.body + `
})
`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatalf("missing interaction check: failed=%t checks=%d", g.Failed(), len(g.Checks))
				}
				n := 0
				for _, op := range g.Operations {
					if op.Name == tc.target {
						n++
						wantRecorded := n == 2 || tc.preRetained
						if got := checkedResult(g, op); got != wantRecorded {
							t.Errorf("call %d (%s): checkedResult=%t, want %t", n, tc.target, got, wantRecorded)
						}
					}
				}
				if n != 2 {
					t.Fatalf("target %s calls=%d, want 2", tc.target, n)
				}
				if gotUncertain := checkHasUnknownDep(g.Checks[0]); gotUncertain != tc.wantDepUnknown {
					t.Errorf("interaction check uncertain=%t, want %t (deps=%+v)", gotUncertain, tc.wantDepUnknown, g.Checks[0].Operands[0].Deps)
				}
				if gotTestUnknown := len(g.Unknowns) > 0; gotTestUnknown != tc.wantTestUnknown {
					t.Errorf("test has unknowns=%t (unknowns=%+v), want %t", gotTestUnknown, g.Unknowns, tc.wantTestUnknown)
				}
			})
		}
	}
}

func TestReturnedReceiver(t *testing.T) {
	const real = "rates.py#Client#price/2"
	const fake = "test_quote.py#Substitute#price/2"
	for _, tc := range []struct{ name, setup, target string }{
		{"typed", "client: rates.Client = app.Client()", real},
		{"module", "client = rates.client", real},
		{"configured", "with patch('app.Client',return_value=Substitute()):\n        client = app.Client()", fake},
		{"opaque value", "with patch('app.Client',return_value=other):\n        client = app.Client()", ""},
		{"opaque call", "with patch('app.Client',new=other):\n        client = app.Client()", ""},
		{"opaque owner", "with patch('app.rates',new=other):\n        client = app.rates.Client()", ""},
		{"earlier", "client = app.Client()\n    with patch('app.Client',new=other):\n        pass", real},
		{"restored", "with patch('app.Client',new=other):\n        pass\n    client = app.Client()", real},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"rates.py": "class Client:\n    def price(self,n): return n*2\nclient = Client()\n",
				"app.py":   "import rates\nfrom rates import Client\n",
				"test_quote.py": `import app, rates
from settings import other
from unittest.mock import patch
class Substitute:
    def price(self,n): return 9
def test_quote():
    ` + tc.setup + `
    assert client.price(2)>0
`,
			})
			if g.Failed() || len(g.Checks) != 1 {
				t.Fatal("missing price check")
			}
			op := g.Checks[0].Operands[0].Origin
			if op == nil || op.StableTarget != tc.target || op.Production != (tc.target == real) || op.Unknown != (tc.target == "") {
				t.Fatalf("receiver method %+v", op)
			}
		})
	}
}

func TestReturnedMember(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			setup, make       string
			original, unknown bool
		}{
			{"const {Client}=app.sdk; jest.replaceProperty(app,'sdk',other)", "Client", true, false},
			{"jest.replaceProperty(app,'sdk',other); const {Client}=app.sdk", "Client", false, true},
			{"jest.replaceProperty(app,'sdk',other)", "app.sdk.Client", false, true},
			{"jest.replaceProperty(app,'sdk',{Client:other})", "app.sdk.Client", false, true},
			{"jest.replaceProperty(app,'sdk',{Client:other}); const alias=app.sdk.Client", "alias", false, true},
			{"const h = jest.replaceProperty(app,'sdk',{Client:other}); const {Client}=app.sdk; h.restore()", "Client", false, true},
			{"jest.spyOn(app.sdk,'Client').mockReturnValue({price:n=>9})", "app.sdk.Client", false, false},
		} {
			t.Run(ext+"/"+tc.setup, func(t *testing.T) {
				g := lowered(t, map[string]string{
					"sdk." + ext: "export class Client{price(n){return n*2}}",
					"app." + ext: "import * as sdk from './sdk';export {sdk}",
					"quote.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as app from './app'
import {other} from 'settings'
test('quote',()=>{
 ` + tc.setup + `
 const client=new ` + tc.make + `()
 expect(client.price(2)).toBeGreaterThan(0)
})`,
				})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing price check")
				}
				v := g.Checks[0].Operands[0]
				if !tc.original && !tc.unknown {
					if v.Kind != "number" || v.Raw != "9" || v.Unknown {
						t.Fatalf("returned function gave %+v", v)
					}
					return
				}
				op := v.Origin
				if op == nil || op.Production != tc.original || op.Unknown != tc.unknown || (op.Target == "") != tc.unknown {
					t.Fatalf("returned member %+v", op)
				}
			})
		}
	}
}

func TestDeferredReceiver(t *testing.T) {
	for _, tc := range []struct {
		body  string
		known bool
	}{
		{"fetch()", true},
		{"AsyncMock(return_value=Substitute())()", false},
	} {
		for _, prefix := range []string{"", "await "} {
			t.Run(prefix+tc.body, func(t *testing.T) {
				g := lowered(t, map[string]string{"test_quote.py": `import pytest
from unittest.mock import AsyncMock
class Substitute:
    def price(self,n): return 9
async def fetch(): return Substitute()
@pytest.mark.asyncio
async def test_quote():
    client = ` + prefix + tc.body + `
    assert client.price(2)>0
`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatal("missing price check")
				}
				op := g.Checks[0].Operands[0].Origin
				known := prefix != "" && tc.known
				if op == nil || op.Unknown == known || op.Production || (op.Target != "") != known {
					t.Fatalf("deferred receiver %+v", op)
				}
			})
		}
	}
}

func TestSavedSpyAfterRestoration(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, fw := range [][2]string{{"jest", "@jest/globals"}, {"vi", "vitest"}} {
			for _, tc := range []struct{ name, body, want string }{
				{"before", "expect(saved()).toBe(7)", "7"},
				{"after", "spy.mockRestore();expect(saved()).not.toBe(7)", ""},
				{"after-handle", "spy.mockRestore();expect(spy()).not.toBe(7)", ""},
				{"after-alias", "saved.mockRestore();expect(saved()).not.toBe(7)", ""},
				{"after-pattern", "spy.mockRestore();expect(pattern()).not.toBe(7)", ""},
				{"real", "spy.mockRestore();expect(rates.load()).toBe(1)", "original"},
				{"once", "spy.mockReturnValueOnce(8);spy.mockRestore();expect(saved()).not.toBe(8)", ""},
				{"bulk-default-saved", fw[0] + ".restoreAllMocks();expect(saved()).toBe(7)", "7"},
				{"bulk-default-binding", fw[0] + ".restoreAllMocks();expect(rates.load()).toBe(1)", "original"},
				{"bulk-once-saved", "spy.mockReturnValueOnce(8);" + fw[0] + ".restoreAllMocks();expect(saved()).toBe(8)", "8"},
				{"clear", "spy.mockClear();expect(saved()).toBe(7)", "7"},
				{"reset", "spy.mockReset();expect(saved()).not.toBe(7)", ""},
				{"reconfig", "spy.mockRestore();spy.mockReturnValue(9);expect(saved()).toBe(9)", "9"},
				{"branch", "if(flag)spy.mockRestore();expect(saved()).not.toBe(8)", ""},
			} {
				key := ext + "/" + fw[0] + "/" + tc.name
				t.Run(key, func(t *testing.T) {
					g := lowered(t, map[string]string{"rates." + ext: "export function load(){return 1}", "rates.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as rates from './rates'
import {flag} from 'settings'
test('price',()=>{
 const spy=` + fw[0] + `.spyOn(rates,'load').mockReturnValue(7)
 const saved=rates.load
 const {load:pattern}=rates
 ` + tc.body + `
})`})
					if g.Failed() || len(g.Checks) != 1 {
						t.Fatalf("checks=%d", len(g.Checks))
					}
					v := g.Checks[0].Operands[0]
					op := v.Origin
					configured := tc.want != "" && tc.want != "original"
					if op == nil || op.Unknown != (tc.want == "") || op.Production != (tc.want == "original") || op.ConfiguredReturn != configured {
						t.Fatalf("checked use %+v", op)
					}
					switch tc.want {
					case "":
						if len(v.Deps) != 0 {
							t.Fatalf("unknown restoration leaked deps %v", v.Deps)
						}
					case "original":
						if op.Target == "" || len(v.Deps) != 1 || v.Deps[0].Raw != "1" {
							t.Fatalf("restored binding target=%q deps=%v, want target and literal 1", op.Target, v.Deps)
						}
					default:
						if len(v.Deps) != 1 || v.Deps[0].Raw != tc.want {
							t.Fatalf("answer %v, want %s", v.Deps, tc.want)
						}
					}
				})
			}
			t.Run(ext+"/"+fw[0]+"/once-only-before-restore", func(t *testing.T) {
				g := lowered(t, map[string]string{"rates." + ext: "export function load(){return 1}", "rates.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as rates from './rates'
test('price',()=>{
 const spy=` + fw[0] + `.spyOn(rates,'load').mockReturnValueOnce(8)
 const saved=rates.load
 expect(saved()).toBe(8)
})`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatalf("checks=%d", len(g.Checks))
				}
				v := g.Checks[0].Operands[0]
				if v.Origin == nil || v.Origin.Unknown || v.Origin.Production || !v.Origin.ConfiguredReturn || len(v.Deps) != 1 || v.Deps[0].Raw != "8" {
					t.Fatalf("once-only before restore origin=%+v deps=%v, want configured 8", v.Origin, v.Deps)
				}
			})
			t.Run(ext+"/"+fw[0]+"/once-only-direct-restore", func(t *testing.T) {
				g := lowered(t, map[string]string{"rates." + ext: "export function load(){return 1}", "rates.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as rates from './rates'
test('price',()=>{
 const spy=` + fw[0] + `.spyOn(rates,'load').mockReturnValueOnce(8)
 const saved=rates.load
 spy.mockRestore()
 expect(saved()).not.toBe(8)
})`})
				if g.Failed() || len(g.Checks) != 1 {
					t.Fatalf("checks=%d", len(g.Checks))
				}
				v := g.Checks[0].Operands[0]
				if v.Origin == nil || !v.Origin.Unknown || v.Origin.Production || v.Origin.ConfiguredReturn || len(v.Deps) != 0 {
					t.Fatalf("once-only direct restore origin=%+v deps=%v, want conservative unknown nonproduction with no deps", v.Origin, v.Deps)
				}
			})
			t.Run(ext+"/"+fw[0]+"/bulk-two-slots-and-alias-fallback", func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 1}\nexport function quote(){return 2}",
					"rates.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as rates from './rates'
test('price',()=>{
 const loadSpy=` + fw[0] + `.spyOn(rates,'load').mockReturnValue(7).mockReturnValueOnce(8)
 const quoteSpy=` + fw[0] + `.spyOn(rates,'quote').mockReturnValue(11)
 const saved=rates.load
 const {load:alias}=rates
 ` + fw[0] + `.restoreAllMocks()
 expect(rates.load()).toBe(1)
 expect(rates.quote()).toBe(2)
 expect(saved()).toBe(8)
 expect(alias()).toBe(7)
})`})
				if g.Failed() || len(g.Checks) != 4 {
					t.Fatalf("checks=%d", len(g.Checks))
				}
				loadLive, quoteLive := g.Checks[0].Operands[0], g.Checks[1].Operands[0]
				savedFirst, aliasSecond := g.Checks[2].Operands[0], g.Checks[3].Operands[0]
				if loadLive.Origin == nil || loadLive.Origin.Unknown || !loadLive.Origin.Production || loadLive.Origin.ConfiguredReturn || loadLive.Origin.Target == "" || len(loadLive.Deps) != 1 || loadLive.Deps[0].Raw != "1" {
					t.Fatalf("restored load origin=%+v deps=%v, want production target with 1", loadLive.Origin, loadLive.Deps)
				}
				if quoteLive.Origin == nil || quoteLive.Origin.Unknown || !quoteLive.Origin.Production || quoteLive.Origin.ConfiguredReturn || quoteLive.Origin.Target == "" || quoteLive.Origin.Target == loadLive.Origin.Target || len(quoteLive.Deps) != 1 || quoteLive.Deps[0].Raw != "2" {
					t.Fatalf("restored quote origin=%+v deps=%v, want distinct production target with 2", quoteLive.Origin, quoteLive.Deps)
				}
				if savedFirst.Origin == nil || savedFirst.Origin.Unknown || savedFirst.Origin.Production || !savedFirst.Origin.ConfiguredReturn || len(savedFirst.Deps) != 1 || savedFirst.Deps[0].Raw != "8" {
					t.Fatalf("first saved alias call origin=%+v deps=%v, want queued configured 8", savedFirst.Origin, savedFirst.Deps)
				}
				if aliasSecond.Origin == nil || aliasSecond.Origin.Unknown || aliasSecond.Origin.Production || !aliasSecond.Origin.ConfiguredReturn || len(aliasSecond.Deps) != 1 || aliasSecond.Deps[0].Raw != "7" {
					t.Fatalf("second saved alias call origin=%+v deps=%v, want fallback configured 7", aliasSecond.Origin, aliasSecond.Deps)
				}
			})
			t.Run(ext+"/"+fw[0]+"/alias-restore-preserves-sibling-and-restores-binding", func(t *testing.T) {
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 1}\nexport function quote(){return 2}",
					"rates.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as rates from './rates'
test('price',()=>{
 ` + fw[0] + `.spyOn(rates,'load').mockReturnValue(7)
 ` + fw[0] + `.spyOn(rates,'quote').mockReturnValue(11)
 const saved=rates.load
 saved.mockRestore()
 expect(saved()).not.toBe(7)
 expect(rates.load()).toBe(1)
 expect(rates.quote()).toBe(11)
})`})
				if g.Failed() || len(g.Checks) != 3 {
					t.Fatalf("checks=%d", len(g.Checks))
				}
				savedUse, loadLive, quoteLive := g.Checks[0].Operands[0], g.Checks[1].Operands[0], g.Checks[2].Operands[0]
				if savedUse.Origin == nil || !savedUse.Origin.Unknown || savedUse.Origin.Production || savedUse.Origin.ConfiguredReturn || len(savedUse.Deps) != 0 {
					t.Fatalf("saved handle after alias restore origin=%+v deps=%v, want unknown nonproduction with no deps", savedUse.Origin, savedUse.Deps)
				}
				if loadLive.Origin == nil || loadLive.Origin.Unknown || !loadLive.Origin.Production || loadLive.Origin.ConfiguredReturn || loadLive.Origin.Target == "" || len(loadLive.Deps) != 1 || loadLive.Deps[0].Raw != "1" {
					t.Fatalf("restored load binding origin=%+v deps=%v, want production target with 1", loadLive.Origin, loadLive.Deps)
				}
				if quoteLive.Origin == nil || quoteLive.Origin.Unknown || !quoteLive.Origin.Production || !quoteLive.Origin.ConfiguredReturn || len(quoteLive.Deps) != 1 || quoteLive.Deps[0].Raw != "11" {
					t.Fatalf("untouched sibling spy origin=%+v deps=%v, want active spied production member with configured 11", quoteLive.Origin, quoteLive.Deps)
				}
			})
		}
	}
}

func TestCleanupMemberSelection(t *testing.T) {
	for _, tc := range []struct {
		setup, callee, arg string
		registered         bool
	}{
		{"pass", "self.addCleanup", "finish", true},
		{"self.temp = 1", "self.addCleanup", "finish", true},
		{"self.addCleanup = other", "self.addCleanup", "finish", false},
		// The resolver cannot prove which assignment supplies this method.
		{"saved = self.addCleanup; self.addCleanup = other; self.addCleanup = saved", "self.addCleanup", "finish", false},
		{"disable(self)", "self.addCleanup", "finish", false},
		{"saved = self.addCleanup; other(self)", "self.addCleanup", "finish", false},
		{"saved = self.addCleanup; other(self)", "saved", "finish", true},
		{"disable(self); saved = self.addCleanup", "saved", "finish", false},
		{"saved = self.addCleanup; disable(self)", "saved", "finish", true},
		{"pass", "self.addCleanup", "disable(self)", true},
	} {
		t.Run(tc.setup+"/"+tc.callee+"/"+tc.arg, func(t *testing.T) {
			g := lowered(t, map[string]string{"test_service.py": `import unittest
from settings import other, report
def finish():
    report()
def disable(tc):
    tc.addCleanup = None
    return finish
class ServiceTest(unittest.TestCase):
    def setUp(self):
        ` + tc.setup + `
        ` + tc.callee + "(" + tc.arg + `)
    def test_value(self):
        self.assertTrue(self)
`})
			var ran, registered, unknown int
			for _, op := range g.Operations {
				switch {
				case op.StableTarget == "test_service.py#finish/0":
					ran++
				case op.Name == tc.callee && op.Total:
					registered++
				case op.Name == tc.callee && op.Unknown:
					unknown++
				}
			}
			want := 0
			if tc.registered {
				want = 1
			}
			if g.Failed() || ran != want || registered != want || unknown != 1-want {
				t.Fatalf("registered=%d unknown=%d ran=%d", registered, unknown, ran)
			}
		})
	}
}

func TestMethodAfterSetter(t *testing.T) {
	for _, setup := range []string{"x.temp = 1", "x.price = Fake()", "x.price = None"} {
		for _, read := range []string{"assert b.price() == 10", "saved = b.price; assert saved() == 10"} {
			t.Run(setup+"/"+read, func(t *testing.T) {
				g := lowered(t, map[string]string{"test_shop.py": `class Box:
    def price(self): return 10
class Fake:
    def __call__(self): return 99
def swap(x):
    ` + setup + `
def test_box():
    b = Box()
    swap(b)
    ` + read + "\n"})
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
					t.Fatal("missing price check")
				}
				op := g.Checks[0].Operands[0].Origin
				original := setup == "x.temp = 1"
				if op == nil || op.Unknown == original || (op.StableTarget == "test_shop.py#Box#price/1") != original {
					t.Fatalf("price selection %+v", op)
				}
			})
		}
	}
}

func TestEscapedSpyOwner(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, fw := range [][2]string{{"jest", "@jest/globals"}, {"vi", "vitest"}} {
			const local = "export function load(){return 1}"
			for _, tc := range []struct{ source, step, read, want string }{
				{local, "mutate(first)", "saved", ""},
				{local, "mutate(second)", "first.load", ""},
				{local, "mutate(second)", "saved", ""},
				{local, "mutate({held:second})", "saved", ""},
				{local, "mutate(other)", "saved", "7"},
				{local, "consume(second)", "saved", "original"},
				{"export {load} from './impl'", "", "saved", "7"},
				{"export {load} from './impl'", "mutate(second)", "saved", ""},
				{"export {load} from './impl'", "mutate(impl)", "saved", ""},
				{"export {load} from './impl'", "mutate(other)", "saved", "7"},
				{"export * from './impl'", "mutate(second)", "saved", ""},
				{"export * from './impl'", "mutate(impl)", "saved", ""},
				{"export * from './impl'", "mutate(other)", "saved", "7"},
				{local, "saved.mockRestore();saved.mockReturnValue(9);mutate(second)", "saved", "9"},
			} {
				t.Run(ext+"/"+fw[0]+"/"+tc.source+"/"+tc.step+"/"+tc.read, func(t *testing.T) {
					g := lowered(t, map[string]string{
						"rates." + ext: tc.source,
						"impl." + ext:  local,
						"other." + ext: "export function load(){return 2}",
						"quote.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as first from './rates'
import * as second from './rates'
import * as impl from './impl'
import * as other from './other'
import {mutate} from 'external-helper'
function consume(obj){obj.load()}
test('quote',()=>{
 const saved=` + fw[0] + `.spyOn(first,'load').mockReturnValueOnce(7)
 ` + tc.step + `
 expect(` + tc.read + `()).toBeGreaterThan(0)
})`,
					})
					if g.Failed() || len(g.Checks) != 1 {
						t.Fatal("missing checked call")
					}
					v := g.Checks[0].Operands[0]
					op := v.Origin
					configured := tc.want != "" && tc.want != "original"
					if op == nil || op.Unknown != (tc.want == "") || op.ConfiguredReturn != configured || tc.want == "original" && (!op.Production || op.Target == "") {
						t.Fatalf("checked use %+v", op)
					}
					if configured && (len(v.Deps) != 1 || v.Deps[0].Raw != tc.want) {
						t.Fatalf("answer %v, want %s", v.Deps, tc.want)
					}
				})
			}
			for _, tc := range []struct{ name, step, want string }{
				{"external-unescaped", "", "7"},
				{"external-same-owner", "mutate(extSecond)", ""},
				{"external-other-owner", "mutate(extOther)", "7"},
			} {
				t.Run(ext+"/"+fw[0]+"/"+tc.name, func(t *testing.T) {
					g := lowered(t, map[string]string{
						"quote.test." + ext: `import {test,expect,` + fw[0] + `} from '` + fw[1] + `'
import * as extFirst from 'pkg-a'
import * as extSecond from 'pkg-a'
import * as extOther from 'pkg-b'
import {mutate} from 'external-helper'
test('quote',()=>{
 const saved=` + fw[0] + `.spyOn(extFirst,'load').mockReturnValueOnce(7)
 ` + tc.step + `
 expect(saved()).toBeGreaterThan(0)
})`,
					})
					if g.Failed() || len(g.Checks) != 1 {
						t.Fatal("missing checked call")
					}
					v := g.Checks[0].Operands[0]
					op := v.Origin
					configured := tc.want != ""
					if op == nil || op.Unknown != !configured || op.ConfiguredReturn != configured {
						t.Fatalf("external namespace checked use %+v", op)
					}
					if configured && (len(v.Deps) != 1 || v.Deps[0].Raw != tc.want) {
						t.Fatalf("external namespace answer %v, want %s", v.Deps, tc.want)
					}
				})
			}
		}
	}
}

func TestAttributeOnDecoratedReceiver(t *testing.T) {
	for _, tc := range []struct {
		decorator, hook string
		known           bool
	}{
		{"", "", true},
		{"@final\n", "", true},
		{"@final\n", "    def __setattr__(self, name, value): pass\n", false},
		{"@opaque\n", "", false},
		{"@final\n@opaque\n", "", false},
	} {
		t.Run(tc.decorator+tc.hook, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"store.py": "class Shop:\n    def price(self, qty): return qty*2\n",
				"test_service.py": `import unittest
from typing import final
from settings import opaque
from store import Shop
` + tc.decorator + `class ServiceTest(unittest.TestCase):
` + tc.hook + `    def setUp(self):
        self.shop = Shop()
    def test_quote(self):
        assert self.shop.price(2) == 4
`,
			})
			if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
				t.Fatal("missing price check")
			}
			op := g.Checks[0].Operands[0].Origin
			if op == nil || op.Unknown == tc.known || op.Production != tc.known || (op.StableTarget == "store.py#Shop#price/2") != tc.known {
				t.Fatalf("stored object method %+v", op)
			}
		})
	}
}

func TestSavedCallableReplacement(t *testing.T) {
	for _, tc := range []struct {
		scope    string
		original bool
	}{
		{"patch('app.price', new=other)", false},
		{"patch('app.price', new=Fake())", false},
		{"patch('app.price'), patch.object(app, 'price', new=other)", false},
		{"patch('app.price', new=other), patch('app.price', new=Fake())", false},
		{"patch('app.price'), patch('app.price', new=before)", true},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			first, second := "9", "9"
			if tc.original {
				first, second = "4", "6"
			}
			g := lowered(t, map[string]string{
				"app.py": "def price(n):return n*2\n",
				"test_prices.py": `import app
from settings import other
from unittest.mock import patch
class Fake:
    def __call__(self,n): return 9
def test_prices():
    before=app.price
    with ` + tc.scope + `:
        saved=app.price
        assert saved(2)==` + first + `
    alias=saved
    assert alias(3)==` + second + `
    assert before(2)==4
    assert app.price(3)==6
`,
			})
			if g.Failed() || len(g.Checks) != 4 {
				t.Fatal("missing checked calls")
			}
			for i, check := range g.Checks {
				op := check.Operands[0].Origin
				original := i >= 2 || tc.original
				if op == nil || op.Production != original || op.Unknown == original || (op.Target != "") != original {
					t.Errorf("check %d call %+v", i, op)
				}
			}
		})
	}
}

func TestReplacementDataAuthority(t *testing.T) {
	for _, tc := range []struct{ value, kind string }{{"7", "number"}, {"[7]", "collection"}} {
		t.Run(tc.kind, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"app.py": "def price(n):return n*2\n",
				"test_prices.py": `import app
import pytest
from unittest.mock import patch
def test_prices():
    with patch("app.price",new=` + tc.value + `):
        saved=app.price
        assert saved==` + tc.value + `
    with pytest.raises(TypeError):
        saved(2)
`,
			})
			if g.Failed() || len(g.Checks) < 1 || g.Checks[0].Operands[0].Kind != tc.kind {
				t.Fatal("lost supplied data")
			}
			for _, op := range g.Operations {
				if op.Name == "saved" {
					if op.Production || op.Target != "" || !op.Unknown {
						t.Fatalf("called original through data: %+v", op)
					}
					return
				}
			}
			t.Fatal("missing saved call")
		})
	}
}

func TestSavedExportReplacement(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"app." + ext: "exports.price=function price(n){return n*2}",
				"app.test." + ext: `import {expect,test} from 'vitest'
import sinon from 'sinon'
import {other} from 'settings'
const app=require('./app')
test('prices',()=>{
  const early=app.price
  sinon.replace(app,'price',other)
  const saved=app.price
  sinon.restore()
  expect(saved(2)).toBe(9)
  expect(early(3)).toBe(6)
  expect(app.price(4)).toBe(8)
})`,
			})
			if g.Failed() || len(g.Checks) != 3 {
				t.Fatal("missing export checks")
			}
			for i, c := range g.Checks {
				op := c.Operands[0].Origin
				if op == nil || op.Unknown != (i == 0) || op.Production != (i != 0) {
					t.Errorf("check %d call %+v", i, op)
				}
			}
		})
	}
}

func TestReplacementKeepsMembers(t *testing.T) {
	for _, first := range []bool{false, true} {
		install, other := "monkeypatch.setattr(app,'limit',alias)\n        assert alias.price(2)==3", "assert other.price(2)==3"
		if !first {
			install, other = other, install
		}
		g := lowered(t, map[string]string{
			"app.py":   "limit=0\n",
			"other.py": "def price(n):return n+1\ndef later(n):return n+2\n",
			"test_price.py": `import app,other
from settings import enabled
def test_price(monkeypatch):
    alias=other
    if enabled:
        ` + install + `
    else:
        ` + other + `
    assert other.later(1)==3
    assert alias.later(1)==3
`,
		})
		if g.Failed() || len(g.Checks) != 4 {
			t.Fatalf("install first=%t checks=%d", first, len(g.Checks))
		}
		for i, c := range g.Checks {
			op := c.Operands[0].Origin
			target := "other.py#price/1"
			if i >= 2 {
				target = "other.py#later/1"
			}
			if op == nil || op.Unknown || !op.Production || op.StableTarget != target {
				t.Errorf("install first=%t check %d call %+v", first, i, op)
			}
		}
	}
}

func TestReplacementReceiverAuthority(t *testing.T) {
	for _, tc := range []struct{ value, early, target string }{
		{"make()", "", ""},
		{"make()", "    _=fake.price\n", ""},
		{"Fake()", "", "test_shop.py#Fake#price/2"},
		{"app.Service()", "", "app.py#Service#price/2"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			g := lowered(t, map[string]string{
				"app.py": "class Service:\n    def price(self,n):return n*2\nsvc=Service()\n",
				"test_shop.py": `import app
from settings import make
from unittest.mock import patch
class Fake:
    def price(self,n): return 9
def test_shop():
    fake=` + tc.value + `
` + tc.early + `    with patch.object(app,'svc',new=fake):
        saved=app.svc
        assert app.svc.price(2)==9
        assert saved.price(2)==9
    assert saved.price(2)==9
    assert app.svc.price(2)==4
`,
			})
			if g.Failed() || len(g.Checks) != 4 {
				t.Fatal("missing service calls")
			}
			for i, c := range g.Checks {
				want := tc.target
				if i == 3 {
					want = "app.py#Service#price/2"
				}
				op := c.Operands[0].Origin
				if op == nil || op.StableTarget != want || op.Unknown != (want == "") || op.Production != (want == "app.py#Service#price/2") {
					t.Errorf("check %d wants %q, got %+v", i, want, op)
				}
			}
		})
	}
}
