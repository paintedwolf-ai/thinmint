package main

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestJointReplacementScope(t *testing.T) {
	files := map[string]string{}
	for _, name := range []string{"ok", "reject"} {
		files[name+".py"] = "def allowed(n):\n    return n!=0\n"
		body := "from " + name + " import allowed\n"
		for i := 1; i <= 10; i++ {
			n, want := i, "True"
			if name == "reject" && i == 10 {
				n, want = 0, "False"
			}
			body += fmt.Sprintf("def test_%d():\n    assert allowed(%d)==%s\n", i, n, want)
		}
		files["test_"+name+".py"] = body
	}
	files["views_test.go"] = `package sample
func TestViews(t *testing.T){
 data:=render()
 if !strings.Contains(string(data),"alpha"){t.Fatal()}
 if !strings.Contains(string(data),"beta"){t.Fatal()}
}
func TestWrite(t *testing.T){
 data:=render()
 if !strings.Contains(string(data),"alpha"){t.Fatal()}
 update(data)
 if !strings.Contains(string(data),"beta"){t.Fatal()}
}`
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Workers: 2, Severity: "low", Rules: []string{"T647", "T203"}})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			counts[f.Rule.ID]++
			if f.Rule.ID == "T647" && g.Declaration.Path != "test_ok.py" || f.Rule.ID == "T203" && g.Test != "TestViews" {
				t.Errorf("unsound replacement for %s", g.Test)
			}
		}
	}
	if counts["T647"] != 1 || counts["T203"] != 1 {
		t.Fatalf("joint replacements: %v", counts)
	}
}
