package conformance_test

import (
	"testing"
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
