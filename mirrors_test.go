package main

import "testing"

func TestScalarIdentityConsumers(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r := scanAllRules(t, map[string]string{
				"lib." + ext: `let i=0
export function next(n){return n + i++}
export function bump(n){return n+1}
export function fresh(n){return {n}}`,
				"sample.test." + ext: `import {next,bump,fresh} from "./lib"
test("self",()=>{const v="text";expect(v).toBe(v)})
test("getter",()=>{let i=0;const rec={get v(){return i++}};expect(rec.v).toBe(rec.v)})
test("copied",()=>{expect(bump(1)).toBe(bump(1))})
test("object",()=>{expect(fresh(1)).toBe(fresh(1))})
test("state",()=>{expect(next(1)).toBe(next(1))})
test("custom",()=>{let i=0;const n={valueOf(){return i++}};expect(bump(n)).toBe(bump(n))})
test("input",()=>{const a=1;const x=bump(a);expect(a).toBe(1)})
test("signed",()=>{const a=0;const x=bump(a);expect(a).toBe(-0)})
test("big",()=>{const a=1;const x=bump(a);expect(a).toBe(1n)})`,
			})
			for name, want := range map[string]string{"self": "T404", "getter": "", "copied": "T605", "object": "", "state": "", "custom": "", "input": "", "signed": "", "big": ""} {
				if d := requireDiagnostic(t, r, name); d.Checks != 1 {
					t.Errorf("%s: got %d checks", name, d.Checks)
				}
				for _, rule := range []string{"T404", "T605"} {
					found := hasRuleForTest(*r, rule, name)
					if found != (rule == want) {
						t.Errorf("%s: %s matched=%t, want %q", name, rule, found, want)
					}
				}
			}
		})
	}
}
