package engine

import "testing"

func TestPendingHandleType(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "case.test." + ext
		for _, tc := range []struct {
			name, before, after string
			want                bool
		}{
			{"handle", "", "", true},
			{"shadow", "class Promise {}", "", false},
			{"opaque handle", "", "inspect(pr);", false},
			{"opaque result", "", "inspect(result);", false},
			{"other check", "", "expect(result.name).toBe('ok');", false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				a, _, op := testedOperation(t, map[string]string{
					"prod." + ext: "export async function compute() { return {name:'ok'}; }",
					file: `import { test, expect } from 'vitest';
import { compute } from './prod';
test('fulfilled value', async () => {
 ` + tc.before + `
 const pr=compute();
 expect(pr).toBeInstanceOf(Promise);
 const result=await pr;
 expect(typeof result).toBe('object');
 expect(typeof result.name).toBe('string');
 ` + tc.after + `
});`,
				}, file, "compute")
				proof, gap, ok := replayConstraintObservation(a, &constraintObservation{operation: op, result: op.Results[0]})
				if ok != tc.want || ok && (proof.first.Kind != "object" || proof.first.Raw != `{"name":""}`) {
					t.Fatalf("admitted=%v proof=%+v gap=%+v", ok, proof, gap)
				}
			})
		}
	}
}
