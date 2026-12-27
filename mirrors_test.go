package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestOracleOrigin(t *testing.T) {
	files := map[string]string{
		"lib.py": `from telemetry import log

def calc(n):
    step=n*3
    return step+1
def fixed(n):
    return 2*3+1
def effect(n):
    log(n)
    return n*3+1
`,
		"test_math.py": `from lib import calc, fixed, effect
def test_mirror():
    x=2
    reference=x*3+1
    assert reference==calc(x)
def test_same_output():
    assert calc(2)==2+5
def test_ignores_input():
    assert fixed(2)==2*3+1
def test_unknown_effect():
    assert effect(2)==2*3+1
`,
		"lib.go": `package demo
func calc(n int)int{return n*3+1}`,
		"lib_test.go": `package demo
import "testing"
func TestMirror(t *testing.T){ x:=2; if calc(x)!=x*3+1{t.Fatal()} }
func TestOther(t *testing.T){ if calc(2)!=7{t.Fatal()} }`,
		"Cargo.toml": `[package]
name = "market"
version = "0.1.0"
edition = "2021"`,
		"tests/mirror.rs": `use market::calc;
#[test] fn integrated(){let x=2;assert_eq!(calc(x),x*3+1);}
#[test] fn integrated_other(){assert_eq!(calc(2),7);}`,
		"src/lib.rs": `pub fn calc(n:i32)->i32{n*3+1}
#[test] fn mirror(){let x=2;assert_eq!(calc(x),x*3+1);}
#[test] fn other(){assert_eq!(calc(2),7);}`,
	}
	for _, ext := range []string{"ts", "js", "tsx"} {
		files["calc"+ext+"."+ext] = `export function calc(n){return n*3+1}`
		files["math.test."+ext] = `import {calc} from "./calc` + ext + `"
 it("mirror",()=>{ const x=2;expect(calc(x)).toBe(x*3+1) })
 it("other",()=>{ expect(calc(2)).toBe(7) })
 it("strict",()=>{ const x=2;expect(calc(x)).toStrictEqual(x*3+1) })
 it("strict other",()=>{ expect(calc(2)).toStrictEqual(7) })`
	}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low", Diagnostics: true, Rules: []string{"T606"}})
	if err != nil {
		t.Fatal(err)
	}
	requireSingleChecks(t, r, map[string]int{"go": 2, "py": 4, "rs": 4, "js": 4, "ts": 4, "tsx": 4})
	want := map[string]string{
		"go/TestMirror":  "lib.go",
		"py/test_mirror": "lib.py",
		"rs/mirror":      "src/lib.rs",
		"rs/integrated":  "src/lib.rs",
	}
	for _, ext := range []string{"ts", "js", "tsx"} {
		want[ext+"/strict"] = "calc" + ext + "." + ext
		want[ext+"/mirror"] = "calc" + ext + "." + ext
	}
	for _, g := range r.Groups {
		key := g.Language + "/" + g.Test
		for _, f := range g.Findings {
			path, ok := want[key]
			if !ok || f.Rule.ID != "T606" {
				t.Errorf("unexpected %s in %s", f.Rule.ID, key)
				continue
			}
			delete(want, key)
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == path && (path != g.Declaration.Path || s.Line == 1) }) {
				t.Errorf("missing production evidence in %s for %s", path, key)
			}
		}
	}
	for key := range want {
		t.Errorf("missing mirrored formula in %s", key)
	}
}

func TestMirrorComparisonSemantics(t *testing.T) {
	files := map[string]string{
		"prod.py": "def calc(x): return x*3+1",
		"test_prod.py": `import unittest
from prod import calc
class Math(unittest.TestCase):
    def test_reference(self):
        x = 2000
        self.assertIs(calc(x), x*3+1)`,
		"prod.go": "package p; func calc(x int) int { return x*3+1 }",
		"prod_test.go": `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestReference(t *testing.T) { x := 2; assert.Same(t, calc(x), x*3+1) }`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["prod"+ext+"."+ext] = `export function calc(x) { return x*3+1 }
export function big(x) { return x*3n+1n }
export function mixed(x) { return x*3+1n }
export function pair(x) { return [x*3+1] }
export function echo(x) { return x+'!' }`
		files["prod.test."+ext] = `import {test, expect} from 'vitest'
import {calc, big, mixed, pair, echo} from './prod` + ext + `'
test('reverse', () => { const x=2; expect(x*3+1).toBe(calc(x)) })
test('big', () => { const x=2n; expect(big(x)).toBe(x*3n+1n) })
test('text', () => { const x='ok'; expect(echo(x)).toBe(x+'!') })
test('different', () => { const x=2; expect(calc(x)).toBe(x+5) })
test('reference', () => { const x=2; expect(pair(x)).toBe([x*3+1]) })
test('negative', () => { const x=2; expect(calc(x)).not.toBe(x*3+1) })
test('weaker', () => { const x=2; expect(calc(x)).toBeLessThanOrEqual(x*3+1) })
test('other domain', () => { expect(calc(2)).toBe(2n*3n+1n) })
test('mixed input', () => { const x=2n; expect(calc(x)).toBe(x*3+1) })
test('mixed output', () => { const x=2; expect(mixed(x)).toBe(x*3+1n) })
test('mixed strict', () => { const x=2; expect(big(x)).toStrictEqual(x*3n+1n) })`
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T606"}, Workers: 1, Diagnostics: true})
	requireSingleChecks(t, r, map[string]int{"go": 1, "py": 1, "js": 11, "ts": 11, "tsx": 11})
	got := map[string][]string{}
	for _, g := range r.Groups {
		got[g.Language] = append(got[g.Language], g.Test)
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		slices.Sort(got[ext])
		if !slices.Equal(got[ext], []string{"big", "reverse", "text"}) {
			t.Errorf("%s: mirrored %v", ext, got[ext])
		}
	}
	if len(got) != 3 {
		t.Errorf("unexpected reference mirror %v", got)
	}
}

func TestScalarIdentityConsumers(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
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
			for name, want := range map[string]string{"self": "T404", "getter": "", "copied": "T605", "object": "", "state": "", "custom": "", "input": "T614", "signed": "", "big": ""} {
				if d := requireDiagnostic(t, r, name); d.Checks != 1 {
					t.Errorf("%s: got %d checks", name, d.Checks)
				}
				for _, rule := range []string{"T404", "T605", "T614"} {
					found := hasRuleForTest(*r, rule, name)
					if found != (rule == want) {
						t.Errorf("%s: %s matched=%t, want %q", name, rule, found, want)
					}
				}
			}
		})
	}
}
