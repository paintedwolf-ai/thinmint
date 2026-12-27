package lower_test

import "testing"

func TestComputedEntryReach(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body string
			reached    bool
		}{
			{"computed", "const o={key:false,[key]:true}; if(o.key)return", true},
			{"label", "const o={key:true}; if(o.key)return", false},
			{"project", "const o={key:false,[key]:true}; if(o.timeout)return", false},
			{"computed literal", "const o={key:false,['timeout']:true}; if(o.timeout)return", false},
			{"dynamic", "const o={[other]:true}; if(o.other)return", true},
			{"pattern", "const {[key]:v}={key:true,timeout:false}; if(v)return", true},
			{"named pattern", "const {key:v}={key:true,timeout:false}; if(v)return", false},
			{"alias", "const o={[key]:true}; const p=o; p.timeout=false; if(o.timeout)return", true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				tests := lowerSource(t, map[string]string{"entry.test." + ext: `import {test,expect} from 'vitest'
import {other} from 'pkg'
test('entry',()=>{
 const key='timeout'
 ` + tc.body + `
 expect(1).toStrictEqual(2)
})`})
				if len(tests) != 1 || len(tests[0].Checks) != 1 {
					t.Fatal("expected one test with one check")
				}
				if got := onPath(tests[0], tests[0].Checks[0]); got != tc.reached {
					t.Errorf("check reached = %t, want %t", got, tc.reached)
				}
			})
		}
	}
}
