package main

import (
	"slices"
	"strings"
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
		"lib.rs": `fn calc(n:i32)->i32{n*3+1}
#[test] fn mirror(){let x=2;assert_eq!(calc(x),x*3+1);}
#[test] fn other(){assert_eq!(calc(2),7);}`,
	}
	for _, ext := range []string{"ts", "js", "tsx"} {
		files["calc"+ext+"."+ext] = `export function calc(n){return n*3+1}`
		files["math.test."+ext] = `import {calc} from "./calc` + ext + `"
 it("mirror",()=>{ const x=2;expect(calc(x)).toBe(x*3+1) })
 it("other",()=>{ expect(calc(2)).toBe(7) })`
	}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low", Diagnostics: true, Rules: []string{"T606"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 6 {
		t.Errorf("declarations %d, want 6 (4 py + 2 go)", r.Run.Tests)
	}
	requireUnsupportedSurfaces(t, r.Run.Unsupported, "rs", "js", "ts", "tsx")
	counts := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			if f.Rule.ID == "T606" && !slices.Contains([]string{"mirror", "test_mirror", "testmirror"}, name) {
				t.Errorf("false positive %s %s", g.Test, f.Rule.ID)
			}
			counts[f.Rule.ID]++
			if len(f.Related) == 0 || f.Rule.ID == "T606" && g.Language != "rs" && !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path != g.Declaration.Path }) {
				t.Errorf("missing supporting spans for %s", g.Test)
			}
		}
	}
	if counts["T606"] != 2 {
		t.Errorf("unexpected matches %v", counts)
		for _, g := range r.Groups {
			t.Log(g.Test, g.Language)
		}
	}
}
