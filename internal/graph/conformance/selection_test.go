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
				name: "direct_definite_mock_opaque_escape",
				body: `const b = jest.fn(() => 5)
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
				name: "direct_definite_mock_explicit_clear",
				body: `const b = jest.fn(() => 5)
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
				name: "direct_definite_mock_unrelated_escape",
				body: `const b = jest.fn(() => 5)
 const other = jest.fn(() => 9)
 b()
 mutate(other)
 b()
 expect(b).toHaveBeenCalledTimes(1)`,
				target:          "b",
				preRetained:     true,
				wantDepUnknown:  false,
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
				body: `const b = jest.fn(() => 5)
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
				if v.Origin == nil || !v.Origin.Unknown || v.Origin.ConfiguredReturn || len(v.Deps) != 0 {
					t.Fatalf("once-only direct restore origin=%+v deps=%v, want conservative unknown with no deps", v.Origin, v.Deps)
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
