package lower

import "testing"

func TestArithmeticDomains(t *testing.T) {
	for _, tc := range []struct {
		arg, formula string
		total        bool
	}{
		{"2n", "x*3n+1n", true},
		{"2", "x*3+1", true},
		{"'ok'", "x+'!'", true},
		{"2n", "x*3+1", false},
		{"2", "x*3+1n", false},
		{"2n", "(x===2n)*3n", false},
		{"2n", "(x==2n)*3n", false},
		{"true", "x*3n", false},
		{"'2'", "x*3n", false},
	} {
		g := lowerFiles(t, map[string]string{
			"prod.js":     "export function calc(x) { return " + tc.formula + " }",
			"num.test.js": "import {calc} from './prod'; test('formula',()=>{calc(" + tc.arg + ")})",
		}, "num.test.js")
		if op := operationNamed(t, g, "calc"); op.Total != tc.total {
			t.Errorf("%s with %s: total=%v", tc.formula, tc.arg, op.Total)
		}
	}
}
