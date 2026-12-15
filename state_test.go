package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
)

func statePairs() []rulePair {
	const start = "def test_update():\n    x=update({'x':1,'y':2},4)\n    assert x['x']"
	return []rulePair{
		{"T685", "test_noop.py", "", start + ">0\n", start + "==4\n"},
		{"T686", "test_preserve.py", "", start + "==4\n", start + "==4\n    assert x['y']==2\n"},
	}
}

func TestRecordReplay(t *testing.T) {
	files := map[string]string{
		"state_test.go": `package p
func TestUnchanged(t *testing.T){x:=update(map[string]int{"a":1,"b":2},4);if x["a"]<=0 {t.Fatal()}}
func TestDiscard(t *testing.T){x:=update(map[string]int{"a":1,"b":2},4);if x["a"]!=4 {t.Fatal()}}
func TestPreserve(t *testing.T){x:=update(map[string]int{"a":1,"b":2},4);if x["a"]!=4 || x["b"]!=2 {t.Fatal()}}
func TestDynamic(t *testing.T){x:=update(map[string]int{external:1,"b":2},4);if x["external"]!=4 {t.Fatal()}}`,
		"test_state.py": `def test_unchanged():
    x=update({'a':1,'b':2},4)
    assert x['a']>0
def test_discard():
    x=update({'a':1,'b':2},4)
    assert x['a']==4
def test_preserve():
    x=update({'a':1,'b':2},4)
    y=x
    assert x['a']==4
    assert y['b']==2
def test_mutation():
    x=update({'a':1,'b':2},4)
    x['a']=4
    assert x['a']==4
def test_duplicate_key():
    x=update({'a':1,'b':2,'a':3},4)
    assert x['a']==4
def test_same_result():
    x=update({'a':1,'b':2},4)
    assert x['a']==4
    assert x['a']!=4
def test_ambiguous():
    x=update({'a':1,'b':2},4)
    assert x['a']==4
    assert check(x)
`,
		"state.rs": `#[test] fn unchanged(){let x=update(State{a:1,b:2},4);assert!(x.a>0);}
#[test] fn discard(){let x=update(State{a:1,b:2},4);assert_eq!(x.a,4);}
#[test] fn preserve(){let x=update(State{a:1,b:2},4);assert_eq!(x.a,4);assert_eq!(x.b,2);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["state.test."+ext] = `
 function apply(s,n){s.a=n;return true}
 it("unchanged",()=>{const x=update({a:1,b:2},4);expect(x.a).toBeGreaterThan(0)})
 it("discard",()=>{const x=update({a:1,b:2},4);expect(x.a).toBe(4)})
 it("preserve",()=>{const x=update({a:1,b:2},4);expect(x.a).toBe(4);expect(x.b).toBe(2)})
 it("stored unchanged",()=>{const x={a:1,b:2};expect(apply(x,4)).toBe(true);expect(x.a).toBeGreaterThan(0)})
 it("stored discard",()=>{const x={a:1,b:2};apply(x,4);expect(x.a).toBe(4)})
 it("mixed discard",()=>{const x=update({a:1,b:2,type:"demo",enabled:true},4);expect(x.a).toBe(4)})
 it("stored preserve",()=>{const x={a:1,b:2};apply(x,4);expect(x.a).toBe(4);expect(x.b).toBe(2)})
 it("wrong status",()=>{const x={a:1,b:2};expect(apply(x,4)).toBe(false);expect(x.a).toBeGreaterThan(0)})
 it("before",()=>{const x={a:1,b:2};expect(x.a).toBe(1);apply(x,4)})
 it("wrong store",()=>{const x={a:1,b:2};apply(x,4);expect(x.a).toBe(5)})
 it("spread",()=>{const x=update({a:1,b:2,...other},4);expect(x.a).toBe(4)})`
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Workers: 2, Severity: "low", Rules: []string{"T685", "T686"}})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			key := g.Declaration.Path + " " + name
			unchanged := strings.HasSuffix(name, "unchanged")
			discard := strings.HasSuffix(name, "discard")
			if !(unchanged && f.Rule.ID == "T685" || discard && f.Rule.ID == "T686") || found[key] || f.Witness == nil {
				t.Errorf("unexpected finding %s %s", key, f.Rule.ID)
				continue
			}
			found[key] = true
			if name == "mixed discard" {
				var y map[string]any
				if err := json.Unmarshal([]byte(f.Witness.Value), &y); err != nil || len(y) != 4 || y["a"] != 4.0 || y["b"] != 0.0 || y["type"] != "" || y["enabled"] != false {
					t.Errorf("%s invalid field defaults %+v", key, f.Witness)
				}
				continue
			}
			var y map[string]int
			if err := json.Unmarshal([]byte(f.Witness.Value), &y); err != nil || len(y) != 2 || y["a"] == 0 || unchanged && (y["a"] != 1 || y["b"] != 2) || discard && (y["a"] != 4 || y["b"] != 0) {
				t.Errorf("%s invalid replay %+v", key, f.Witness)
			}
		}
	}
	if len(found) != 21 {
		t.Fatalf("wanted 21 independent witnesses, got %v", found)
	}
}
