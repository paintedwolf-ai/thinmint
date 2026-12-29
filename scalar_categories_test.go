package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
test("typed", () => { expect(2n).toStrictEqual(2n) })
test("hex", () => { expect(2).toStrictEqual(0x2) })
test("cross", () => { expect(calc(2)).toStrictEqual(2n * 3n + 1n) })
test("reverse", () => { expect(2 * 3 + 1).toStrictEqual(big(2n)) })
test("another", () => { expect(calc(2)).toStrictEqual(2 + 5) })
test("copy", () => { expect(same(2n)).toStrictEqual(same(0x2n)) })
test("different", () => { expect(same(2n)).toStrictEqual(same(2)) })
test("aliased", () => { expect(same(a)).toStrictEqual(same(b)) })
test("imported", () => { expect(same(a)).toStrictEqual(same(2n)) })
test("direct", () => { expect(2).toBe(2) })
test("deep", () => { expect(2).toEqual(2n) })
test("deep alias", () => { const x = 2; calc(x); expect(x).toEqual(2n) })
test("input", () => { const x = 2; calc(x); expect(x).toStrictEqual(0x2) })
test("disjoint", () => { const x = 2; calc(x); expect(x).toStrictEqual(2n) })`,
			}
			stageFixture(t, nil, files)
			r := scanCurrent(t, engine.Options{Rules: []string{"T405", "T605"}, Workers: 1})
			if r.Run.Tests != 14 || r.Run.Checks != 14 || r.Run.Unresolved != 0 {
				t.Fatalf("tests %d checks %d unresolved %d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
			}
			want := map[string]string{"direct": "T405", "typed": "T405", "hex": "T405", "copy": "T605"}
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

func TestNumericInputEquality(t *testing.T) {
	files := map[string]string{
		"input_test.go": `package demo
import ("testing"; "github.com/stretchr/testify/require")
func TestDirect(t *testing.T) { a := 1; require.Equal(t, 1, a) }
func TestSameAlias(t *testing.T) { a := 1; b := 1; require.Equal(t, b, a) }
func TestCross(t *testing.T) { a := 1; require.Equal(t, 1.0, a) }
func TestCrossAlias(t *testing.T) { a := 1; b := 1.0; require.Equal(t, b, a) }
func TestMath(t *testing.T) { a := 1; if a != 1.0 { t.Fatal() } }
func TestTyped(t *testing.T) { a := 1; var b float64 = 1; require.Equal(t, b, a) }
func TestParen(t *testing.T) { a := 1; var b float64 = ((1)); require.Equal(t, b, a) }
func TestAssigned(t *testing.T) { a := 1; var b float64; b = ((1)); require.Equal(t, b, a) }`,
		"test_input.py": `def test_real():
    a = 1
    assert a == 1.0`,
	}
	initFactTestRepo(t, files)
	probe, err := query.Compile([]query.Source{{Name: "ml.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: ML
  title: Matching literals
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      fact: [matching_literals, item]
  witness: source_span
  risk: Probe.
  advice: Probe.
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	r := mustScan(t, probe, engine.Options{Severity: "low", Diagnostics: true})
	if r.Run.Tests != 9 || r.Run.Checks != 9 || r.Run.Unresolved != 0 {
		t.Fatalf("tests %d checks %d unresolved %d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	for _, name := range []string{"TestDirect", "TestSameAlias", "TestMath", "test_real"} {
		if !hasRuleForTest(*r, "ML", name) {
			t.Errorf("%s: equal scalar literals went unnoticed", name)
		}
	}
	for _, name := range []string{"TestCross", "TestCrossAlias", "TestTyped", "TestParen", "TestAssigned"} {
		if hasRuleForTest(*r, "ML", name) {
			t.Errorf("%s: unproven scalar literal equivalence", name)
		}
	}
}

func TestSameValueOracleRevisions(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			files := func(before bool) map[string]string {
				body := `import { bump, next, fresh } from "./lib"
`
				for _, tc := range []struct{ name, call, reference string }{
					{"self", "bump(1)", "x"}, {"alias", "bump(1)", "y"},
					{"repeat", "bump(1)", "bump(1)"}, {"changed", "bump(3)", "x"},
					{"state", "next(1)", "x"}, {"fresh", "fresh(1)", "fresh(1)"}, {"open", "load(1)", "x"},
				} {
					if before {
						if tc.name == "changed" {
							tc.call = "bump(1)"
						}
						tc.reference = "2"
					}
					body += "test('" + tc.name + "',()=>{const x=" + tc.call + ";const y=x;expect(x).toBe(" + tc.reference + ")})\n"
				}
				return map[string]string{
					"lib." + ext: `let i=1
export function next(n){return n+i++}
export function bump(n){return n+1}
export function fresh(n){return {n}}`,
					"sample.test." + ext: body,
				}
			}
			r := scanRevisions(t, files(true), files(false), "T651")
			if r.Run.Tests != 7 || r.Run.Checks != 7 {
				t.Fatalf("%d tests, %d checks", r.Run.Tests, r.Run.Checks)
			}
			for _, name := range []string{"self", "alias", "repeat", "changed", "state", "fresh", "open"} {
				if hasRuleForTest(*r, "T651", name) != (name == "self" || name == "alias") {
					t.Errorf("%s: wrong independence judgment", name)
				}
			}
		})
	}
}
