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
		"src/lib.rs": `pub fn calc(n:i32)->i32{n*3+1}`,
		"tests/mirror.rs": `use market::calc;
#[test] fn integrated(){let x=2;assert_eq!(calc(x),x*3+1);}
#[test] fn integrated_other(){assert_eq!(calc(2),7);}`,
		"lib.rs": `fn calc(n:i32)->i32{n*3+1}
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
		"rs/mirror":      "lib.rs",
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
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == path && (path != "lib.rs" || s.Line == 1) }) {
				t.Errorf("missing production evidence in %s for %s", path, key)
			}
		}
	}
	for key := range want {
		t.Errorf("missing mirrored formula in %s", key)
	}
}
