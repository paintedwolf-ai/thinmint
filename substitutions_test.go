package main

import (
	"fmt"
	"os"
	"path/filepath"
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

	rulePath := filepath.Join(t.TempDir(), "family_success.yaml")
	const customRule = `schema: thinmint.rules/v1
rules:
  - id: R_FAMILY_SUCCESS
    title: Every case expects true
    scope: family
    severity: low
    claim: admits
    select:
      from: families
      as: group
      where:
        all:
          - call: [family.varied, group]
          - every:
              from: group.cases
              as: member
              where:
                exists:
                  from: member.checks
                  as: check
                  where:
                    fact: [true_literal, check.expected]
    witness: case_matrix
    risk: The cases all check a true outcome.
    advice: Include a rejecting case if rejection is part of the contract.
`
	if err := os.WriteFile(rulePath, []byte(customRule), 0o600); err != nil {
		t.Fatal(err)
	}
	customPlan, err := compile(rulePath, false)
	if err != nil {
		t.Fatal(err)
	}
	rFam, err := engine.Scan(customPlan, engine.Options{Workers: 2, Severity: "low", Rules: []string{"R_FAMILY_SUCCESS"}})
	if err != nil {
		t.Fatal(err)
	}
	famCount := 0
	for _, g := range rFam.Groups {
		for range g.Findings {
			famCount++
			if g.Declaration.Path != "test_ok.py" {
				t.Errorf("unexpected family for %s", g.Declaration.Path)
			}
		}
	}
	if famCount != 1 {
		t.Fatalf("families expecting true: %d, want 1", famCount)
	}
}
