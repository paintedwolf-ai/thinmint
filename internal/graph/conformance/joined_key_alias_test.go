package conformance_test

import "testing"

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
					if op.ConfiguredReturn {
						n++
						if checkedResult(g, op) != (n == 2 || tc.retained) {
							t.Fatalf("call %d has wrong recorded status: %+v (retained=%v)", n, op, tc.retained)
						}
					}
				}
				if n != 2 {
					t.Fatalf("configured calls %d, want 2", n)
				}
			})
		}
	}
}
