package main

import (
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"strings"
	"testing"
)

func TestReturnOnObservedResult(t *testing.T) {
	files := map[string]string{
		"calc.go": "package p\nfunc next(x int) int { return x+1 }",
		"calc_test.go": `package p; import "testing"
func TestBypass(t *testing.T){x:=next(3);if x==0{return};if x!=4{t.Fatal()}}
func TestFailed(t *testing.T){x:=next(3);if x==0{t.Error("missing");return};if x!=4{t.Fatal()}}
func TestSkip(t *testing.T){x:=next(3);if x==0{t.Skip();return};if x!=4{t.Fatal()}}
func TestCleanup(t *testing.T){x:=next(3);defer unknown(x);if x==0{return};if x!=4{t.Fatal()}}`,
		"lib.rs": `fn next(x:i32)->i32 { x + 1 }
 #[test] fn bypass(){let x=next(3);if x==0 {return;}assert_eq!(x,4);}
 #[test] fn unrelated(){let x=next(3);if x==0 {return;}assert_eq!(next(4),5);}`,
		"numbers.py": "def inc(x):\n    return x+1\n",
		"test_numbers.py": `from numbers import inc

def test_bypass():
    x=inc(3)
    if 0==x:
        return
    assert x==4

def test_same():
    x=inc(3)
    if x==4:
        return
    assert x==4

def test_error():
    _,err=validate()
    if err is not None:
        return
    assert err is None

def test_unrelated():
    x=inc(3)
    if mode==0:
        return
    assert x==4

def test_prechecked():
    x=inc(3)
    assert x>0
    if x==0:
        return
    assert x==4

def test_mock():
    sink.assert_called_once()
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["calc"+ext+"."+ext] = "export function inc(x){return x+1}"
		files["calc"+ext+".test."+ext] = `import {inc} from "./calc` + ext + `"
 it("bypass",()=>{const x=inc(3);if (x===0) return;expect(x).toBe(4)})
 it("other",()=>{const x=inc(3);if (x===0) return;expect(inc(3)).toBe(4)})`
	}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		if g.Test == "test_mock" {
			t.Errorf("a mock invocation is an observation: %+v", g)
		}
		for _, f := range g.Findings {
			if f.Rule.ID != "T623" {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(g.Test), "bypass") || len(f.Related) < 2 {
				t.Errorf("invalid path proof for %s: %+v", g.Test, f)
			}
			seen[g.Language]++
		}
	}
	for _, lang := range []string{"go", "py"} {
		if seen[lang] != 1 {
			t.Errorf("%s result bypasses: %v", lang, seen)
		}
	}
	if len(r.Run.Unsupported) < 4 {
		t.Errorf("expected unsupported surface notices for rs/js/ts/tsx, got %+v", r.Run.Unsupported)
	}
}
