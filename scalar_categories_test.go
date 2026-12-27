package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestNumericOracleCategories(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			files := map[string]string{
				"source." + ext: `export function calc(x) { return x * 3 + 1 }
export function big(x) { return x * 3n + 1n }
export function same(x) { return x }
export const a = 2
export const b = 2n`,
				"source.test." + ext: `import { test, expect } from "vitest"
import { calc, big, same, a, b } from "./source"
test("typed", () => { const x = 2n; expect(big(x)).toStrictEqual(x * 3n + 1n) })
test("hex", () => { expect(calc(2)).toStrictEqual(0x2 * 3 + 1) })
test("cross", () => { expect(calc(2)).toStrictEqual(2n * 3n + 1n) })
test("reverse", () => { expect(2 * 3 + 1).toStrictEqual(big(2n)) })
test("another", () => { expect(calc(2)).toStrictEqual(2 + 5) })
test("copy", () => { expect(same(2n)).toStrictEqual(same(0x2n)) })
test("different", () => { expect(same(2n)).toStrictEqual(same(2)) })
test("aliased", () => { expect(same(a)).toStrictEqual(same(b)) })
test("imported", () => { expect(same(a)).toStrictEqual(same(2n)) })
test("input", () => { const x = 2; calc(x); expect(x).toStrictEqual(0x2) })
test("disjoint", () => { const x = 2; calc(x); expect(x).toStrictEqual(2n) })`,
			}
			stageFixture(t, nil, files)
			r := scanCurrent(t, engine.Options{Rules: []string{"T605", "T606", "T614"}, Workers: 1})
			if r.Run.Tests != 11 || r.Run.Checks != 11 || r.Run.Unresolved != 0 {
				t.Fatalf("tests %d checks %d unresolved %d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
			}
			want := map[string]string{"typed": "T606", "hex": "T606", "copy": "T605", "input": "T614"}
			for _, g := range r.Groups {
				if len(g.Findings) != 1 || want[g.Test] != g.Findings[0].Rule.ID {
					t.Errorf("unexpected oracle finding for %s", g.Test)
				}
				delete(want, g.Test)
			}
			if len(want) != 0 {
				t.Errorf("missing oracle evidence %v", want)
			}
		})
	}
}

func TestNumericOracleRevisions(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			files := func(before bool) map[string]string {
				body := `import { test, expect } from "vitest"
import { same } from "./source"
`
				for _, tc := range []struct{ name, input, reference string }{
					{"equivalent", "2", "same(0x2)"},
					{"split", "2", "same(2n)"},
					{"replaced", "2n", "same(2n)"},
				} {
					if before {
						tc.input, tc.reference = "2", "2"
					}
					body += "test('" + tc.name + "', () => { expect(same(" + tc.input + ")).toStrictEqual(" + tc.reference + ") })\n"
				}
				return map[string]string{
					"source." + ext:      "export function same(x) { return x }",
					"source.test." + ext: body,
				}
			}
			r := scanRevisions(t, files(true), files(false), "T605", "T651")
			if r.Run.Tests != 3 || r.Run.Checks != 3 || r.Run.Unresolved != 0 {
				t.Fatalf("tests %d checks %d unresolved %d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
			}
			for _, name := range []string{"equivalent", "split", "replaced"} {
				// Two calls can agree today without sharing the base input.
				if hasRuleForTest(*r, "T605", name) != (name != "split") || hasRuleForTest(*r, "T651", name) != (name == "equivalent") {
					t.Errorf("%s: wrong copied or changed oracle", name)
				}
			}
		})
	}
}
