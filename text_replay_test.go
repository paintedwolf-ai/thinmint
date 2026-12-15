package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
	"github.com/paintedwolf-ai/thin/internal/query"
)

func textPairs() []rulePair {
	return []rulePair{
		{"T689", "test_edge.py", "", "def test_x():\n    assert normalize('old a').startswith('old')\n", "def test_x():\n    assert normalize('old a').startswith('new')\n"},
		{"T690", "test_order.py", "", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n    assert out=='red blue'\n"},
		{"T691", "regex.test.js", "", `it("case",()=>{assert(value,/required/)})`, `it("case",()=>{assert(/required/.test(value))})`},
	}
}

func TestReplayTextAndTail(t *testing.T) {
	files := map[string]string{
		"example.go": `package p
func list() []int{return []int{1,2}}`,
		"example_test.go": `package p
func TestBoundary(t *testing.T){if !strings.HasPrefix(convert("red blue"),"red"){t.Fatal()}}
func TestTail(t *testing.T){rows,err:=fetch();if err!=nil{t.Fatal()};for _,row:=range rows{if row!=1{t.Fatal()}}}
func TestTyped(t *testing.T){for _,row:=range list(){if row!=1{t.Fatal()}}}
func TestNonempty(t *testing.T){rows,err:=fetch();if err!=nil{t.Fatal()};if len(rows)<1{t.Fatal()};for _,row:=range rows{if row!=1{t.Fatal()}}}
func TestWrite(t *testing.T){rows,err:=fetch();if err!=nil{t.Fatal()};rows[0]=1;for _,row:=range rows{if row!=1{t.Fatal()}}}`,
		"text.rs": `#[test] fn boundary(){assert!(convert("red blue").ends_with("blue"));}
 #[test] fn tail(){assert_eq!(ready(),true);for row in fetch(){assert_eq!(row,1);}}
 #[test] fn exact(){let s=convert("red blue");assert!(s.ends_with("blue"));assert_eq!(s,"blue");}`,
		"test_edges.py": `def test_boundary():
    assert convert('red blue').endswith('blue')
def test_tail():
    assert ready()
    for row in fetch():
        assert row==1
def test_alias():
    s=convert('red blue')
    alias=s
    assert s.startswith('red')
    assert alias=='red'
def test_not_edge():
    assert convert('red blue').startswith('blue',4)
def test_exact():
    assert ready()
    rows=fetch()
    for row in rows:
        assert row==1
    assert len(rows)==2
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["edge.test."+ext] = `it("boundary",()=>{assert(convert("red blue").startsWith("red"))})
 it("tail",()=>{expect(ready()).toBe(true);for(const row of fetch()){expect(row).toBe(1)}})
 it("empty",()=>{expect(ready()).toBe(true);for(const row of fetch()){expect(row).not.toBe(1)}})
 it("offset",()=>{assert(convert("red blue").startsWith("blue",4))})
 it("message",()=>{assert.ok(value,/required/)})
 it("checked",()=>{assert.ok(/required/.test(value))})`
	}
	counts := map[string]int{}
	audit, err := compile(contractAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	scanRevisions(t, files, files)
	for _, bundle := range []struct {
		plan *query.Plan
		ids  []string
	}{{builtin, []string{"T689", "T691"}}, {audit, []string{"T692"}}} {
		r, err := engine.Scan(bundle.plan, engine.Options{Rules: bundle.ids, Severity: "low"})
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				name := strings.ToLower(g.Test)
				counts[g.Language+"/"+f.Rule.ID]++
				valid := f.Rule.ID == "T689" && strings.HasSuffix(name, "boundary") && f.Witness.Value == "red blue" || f.Rule.ID == "T691" && name == "message" || f.Rule.ID == "T692" && (strings.HasSuffix(name, "tail") || name == "testtyped") && f.Witness.Value == "[]"
				if !valid {
					t.Errorf("unexpected %s %s %+v", name, f.Rule.ID, f.Witness)
				}
			}
		}
	}
	for _, lang := range []string{"go", "rs", "py", "js", "ts", "tsx"} {
		n := 1
		if lang == "go" {
			n = 2
		}
		if counts[lang+"/T689"] != 1 || counts[lang+"/T692"] != n {
			t.Errorf("missing %s: %v", lang, counts)
		}
	}
	if counts["js/T691"]+counts["ts/T691"]+counts["tsx/T691"] != 3 {
		t.Error(counts)
	}
}
