package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func textPairs() []rulePair {
	return []rulePair{
		{"T689", "test_edge.py", "", "def test_x():\n    assert normalize('old a').startswith('old')\n", "def test_x():\n    assert normalize('old a').startswith('new')\n"},
		{"T690", "test_order.py", "", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n    assert out=='red blue'\n"},
		{"T691", "regex.test.js", "", `it("case",()=>{assert(value,/required/)})`, `it("case",()=>{assert(/required/.test(value))})`},
	}
}

func TestReplayText(t *testing.T) {
	files := map[string]string{
		"example_test.go": `package p
func TestBoundary(t *testing.T){if !strings.HasPrefix(convert("red blue"),"red"){t.Fatal()}}
`,
		"text.rs": `#[test] fn boundary(){assert!(convert("red blue").ends_with("blue"));}
 #[test] fn exact(){let s=convert("red blue");assert!(s.ends_with("blue"));assert_eq!(s,"blue");}`,
		"test_edges.py": `def test_boundary():
    assert convert('red blue').endswith('blue')
def test_alias():
    s=convert('red blue')
    alias=s
    assert s.startswith('red')
    assert alias=='red'
def test_not_edge():
    assert convert('red blue').startswith('blue',4)
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["edge.test."+ext] = `it("boundary",()=>{assert(convert("red blue").startsWith("red"))})
 it("offset",()=>{assert(convert("red blue").startsWith("blue",4))})
 it("message",()=>{assert.ok(value,/required/)})
 it("checked",()=>{assert.ok(/required/.test(value))})`
	}
	counts := map[string]int{}
	builtin, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	scanRevisions(t, files, files)
	r, err := engine.Scan(builtin, engine.Options{Rules: []string{"T689", "T691"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			counts[g.Language+"/"+f.Rule.ID]++
			valid := f.Rule.ID == "T689" && strings.HasSuffix(name, "boundary") && f.Witness.Value == "red blue" || f.Rule.ID == "T691" && name == "message"
			if !valid {
				t.Errorf("unexpected %s %s %+v", name, f.Rule.ID, f.Witness)
			}
		}
	}
	for _, lang := range []string{"go", "rs", "py", "js", "ts", "tsx"} {
		if counts[lang+"/T689"] != 1 {
			t.Errorf("missing %s: %v", lang, counts)
		}
	}
	if counts["js/T691"]+counts["ts/T691"]+counts["tsx/T691"] != 3 {
		t.Error(counts)
	}
}
