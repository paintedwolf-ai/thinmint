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
		"lib.py": `def calc(n):
    step=n*3
    return step+1
def fixed(n):
    return 2*3+1
def effect(n):
    log(n)
    return n*3+1
`,
		"test_math.py": `from unittest.mock import Mock
from lib import calc, fixed, effect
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
def test_configured():
    stub=Mock(return_value="A")
    observed=stub("B")
    assert "A"==observed
def test_argument():
    stub.return_value="A"
    assert stub("B")=="B"
def test_rebind():
    stub.return_value=4
    stub=other
    assert stub()==4
def test_replace():
    stub.return_value=4
    stub.return_value=5
    assert stub()==4
def test_alias_refresh():
    stub=Mock(return_value=4)
    alias=stub
    alias.return_value=5
    assert stub()==4
def test_alias_configured():
    stub=Mock(return_value=4)
    alias=stub
    alias.return_value=5
    assert stub()==5
def test_side_effect():
    stub.return_value=4
    stub.side_effect=load
    assert stub()==4
`,
		"lib.go": `package demo
func calc(n int)int{return n*3+1}`,
		"lib_test.go": `package demo; import "testing"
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
 it("other",()=>{ expect(calc(2)).toBe(7) })
 it("configured",()=>{ const stub=vi.fn().mockReturnValue("A"); expect(stub("B")).toBe("A") })
 it("promise",async()=>{stub.mockResolvedValue(5);expect(await stub()).toBe(5)})
 it("unawaited",()=>{stub.mockResolvedValue(5);expect(stub()).toBe(5)})
 it("argument",()=>{stub.mockReturnValue("A");expect(stub("B")).toBe("B")})
 it("reset",()=>{stub.mockReturnValue(2);stub.mockReset();expect(stub()).toBe(2)})`
	}
	files = supported(t, files)
	t.Run("undeclared", func(t *testing.T) {
		bare := map[string]string{"test_bare.py": "def test_configured():\n    stub=Mock(return_value=\"A\")\n    observed=stub(\"B\")\n    assert \"A\"==observed\n"}
		staysOpen(t, scanRevisions(t, map[string]string{"README": "x\n"}, bare, "T602"), "T602")
	})
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low", Rules: []string{"T602", "T606"}})
	if err != nil {
		t.Fatal(err)
	}
	tests, mirrored, configured := 0, 0, 0
	for lang, n := range map[string][3]int{"py": {11, 1, 2}, "go": {2, 1, 0}, "rs": {2, 1, 0}, "js": {7, 1, 2}, "ts": {7, 1, 2}, "tsx": {7, 1, 2}} {
		if len(surfacesOn(t, lang)) > 0 {
			tests, mirrored, configured = tests+n[0], mirrored+n[1], configured+n[2]
		}
	}
	if r.Run.Tests != tests {
		t.Errorf("declarations %d", r.Run.Tests)
	}
	counts := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			if f.Rule.ID == "T606" && !slices.Contains([]string{"mirror", "test_mirror", "testmirror"}, name) || f.Rule.ID == "T602" && !slices.Contains([]string{"promise", "configured", "test_configured", "test_alias_configured"}, name) {
				t.Errorf("false positive %s %s", g.Test, f.Rule.ID)
			}
			counts[f.Rule.ID]++
			if len(f.Related) == 0 || f.Rule.ID == "T606" && g.Language != "rs" && !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path != g.Declaration.Path }) {
				t.Errorf("missing supporting spans for %s", g.Test)
			}
		}
	}
	if counts["T606"] != mirrored || counts["T602"] != configured {
		t.Errorf("unexpected matches %v", counts)
		for _, g := range r.Groups {
			t.Log(g.Test, g.Language)
		}
	}
}
