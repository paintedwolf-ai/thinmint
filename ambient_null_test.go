package main

import "testing"

func TestAmbientNullShadowing(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, pre, body string
			want            bool
		}{
			{"ambient", "", "expect(got).not.toBe(undefined)", true},
			{"null", "const undefined='ok';", "expect(got).not.toBe(null)", true},
			{"local", "", "const undefined='ok'; expect(got).not.toBe(undefined)", false},
			{"module", "const undefined='ok';", "expect(got).not.toBe(undefined)", false},
			{"parameter", "", "function check(undefined){expect(got).not.toBe(undefined)} check('ok')", false},
			{"destructured", "", "const {value:undefined} = {value:'ok'}; expect(got).not.toBe(undefined)", false},
			{"import", "import {answer as undefined} from './prod';", "expect(got).not.toBe(undefined)", false},
			{"before declaration", "", "expect(got).not.toBe(undefined); const undefined='ok'", false},
			{"outside block", "", "{ const undefined='ok'; } expect(got).not.toBe(undefined)", true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				r := scanAllRules(t, map[string]string{
					"prod." + ext:        "export const answer='ok';export function compute(){return 'ok'}",
					"sample.test." + ext: "import {compute} from './prod';" + tc.pre + "test('availability',()=>{const got=compute();" + tc.body + "})",
				})
				if hasRule(r, "T703") != tc.want {
					t.Errorf("availability match, want %v: %+v", tc.want, r.Groups)
				}
			})
		}
	}
}
