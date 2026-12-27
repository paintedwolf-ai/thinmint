package main

import "testing"

func TestScalarGuardReplay(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		files := map[string]string{
			"prod." + ext: "export function compute(x) { return x; }",
			"replay.test." + ext: `
import { compute } from "./prod"
import { expect, test } from "vitest"
import assert from "node:assert"
test("number", () => { const v = compute(1); if (v === 0) return; expect(v).toStrictEqual(0n) })
test("integer", () => { const v = compute(1); if (v === 0n) return; assert.deepStrictEqual(v, 0) })
test("same", () => { const v = compute(1); if (v === 0n) return; expect(v).toStrictEqual(0n) })
test("loose", () => { const v = compute(1); if (v == 0n) return; expect(v).toStrictEqual(0) })
test("negative", () => { const v = compute(1); if (v === 0n) return; expect(v).not.toStrictEqual(0) })
test("signed", () => { const v = compute(1); if (v === -0) return; expect(v).toStrictEqual(0) })
test("matcher", () => { const v = compute(1); if (v === 0) return; expect(v).toStrictEqual(expect.any(Number)) })
test("local", () => {
  const assert = { deepStrictEqual(x, y) { return x == y } }
  const v = compute(1); if (v === 0n) return; assert.deepStrictEqual(v, 0)
})
`,
		}
		r := scanTempFiles(t, files, "T623")
		if r.Run.Tests != 8 {
			t.Fatalf("%s: %d tests", ext, r.Run.Tests)
		}
		want := map[string]int{"number": 5, "integer": 6}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if line, ok := want[g.Test]; !ok || f.Span.Line != line || f.Witness == nil || f.Witness.Type != "feasible_path" {
					t.Errorf("%s: unexpected guard evidence for %s at %d: %+v", ext, g.Test, f.Span.Line, f.Witness)
				}
				delete(want, g.Test)
			}
		}
		if len(want) != 0 {
			t.Errorf("%s: missing distinct-category guards %v", ext, want)
		}
	}
}
