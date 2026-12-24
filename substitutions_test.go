package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestJointReplacementScope(t *testing.T) {
	files := map[string]string{}
	files["sample.go"] = `package sample
func render(s string) string { return s }`
	files["views_test.go"] = `package sample
import (
	"strings"
	"testing"
)
func TestViews(t *testing.T){
 data:=render("alpha beta")
 if !strings.Contains(data,"alpha"){t.Fatal()}
 if !strings.Contains(data,"beta"){t.Fatal()}
}
func TestWrite(t *testing.T){
 data:=render("alpha beta")
 if !strings.Contains(data,"alpha"){t.Fatal()}
 update(data)
 if !strings.Contains(data,"beta"){t.Fatal()}
}`
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r307, err := engine.Scan(p, engine.Options{Workers: 2, Severity: "low", Rules: []string{"T307"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r307.Run.Errors) > 0 {
		t.Fatal(r307.Run.Errors)
	}
	t307Count := 0
	for _, g := range r307.Groups {
		for range g.Findings {
			t307Count++
			if g.Test != "TestViews" {
				t.Errorf("unsound replacement for %s", g.Test)
			}
		}
	}
	if t307Count != 1 {
		t.Fatalf("T307 joint replacements: %d, want 1", t307Count)
	}

}
