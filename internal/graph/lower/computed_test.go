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
			{"number", "const o={'1':true,[1]:false}; if(o['1'])return", true},
			{"text", "const i=1; const o={[i]:true,'1':false}; if(o[i])return", true},
			{"number wins", "const i=1; const o={'1':false,[i]:true}; if(o['1'])return", false},
			{"distinct key", "const o={'[number 1]':false,[1]:true}; if(o['[number 1]'])return", true},
			{"computed numeric pattern", "const {[1]:v}={'1':true}; if(v)return", false},
			{"fraction", "const o={'1.5':true,[1.5]:false}; if(o['1.5'])return", true},
			{"array alias", "const o=[false,true]; const p=o; p['1']=false; if(o[1])return", true},
			{"array slot", "const o=[false,true]; if(o['1'])return", false},
			{"overriding accessor", "const o={timeout:true,get [key](){return false}}; if(o.timeout)return", true},
			{"other accessor", "const o={timeout:true,get alt(){return false}}; if(o.timeout)return", false},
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

func TestTypedEntryKeys(t *testing.T) {
	for _, tc := range []struct {
		key     string
		reached bool
	}{{"1", false}, {"'1'", true}} {
		tests := lowerSource(t, map[string]string{"test_entry.py": `def test_entry():
    o = {1: True, "1": False}
    if o[` + tc.key + `]:
        return
    assert False
`})
		if len(tests) != 1 || len(tests[0].Checks) != 1 || onPath(tests[0], tests[0].Checks[0]) != tc.reached {
			t.Errorf("unexpected reach for key %s", tc.key)
		}
	}
}
