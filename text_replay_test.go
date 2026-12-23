package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestReplayText(t *testing.T) {
	files := map[string]string{
		"example.go": `package p
func convert(s string) string { return s }`,
		"example_test.go": `package p
import (
	"strings"
	"testing"
)
func TestBoundary(t *testing.T){if !strings.HasPrefix(convert("red blue"),"red"){t.Fatal()}}
`,
		"text.rs": `#[test] fn boundary(){assert!(convert("red blue").ends_with("blue"));}
 #[test] fn exact(){let s=convert("red blue");assert!(s.ends_with("blue"));assert_eq!(s,"blue");}`,
		"prod.py": `def convert(s):
    return s
`,
		"test_edges.py": `from prod import convert
def test_boundary():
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
	builtin := bundledPlanForTests(t)
	scanRevisions(t, files, files)
	r, err := engine.Scan(builtin, engine.Options{Rules: []string{"T307"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			counts[g.Language+"/"+f.Rule.ID]++
			valid := f.Rule.ID == "T307" && strings.HasSuffix(name, "boundary") && f.Witness.Value == "red blue"
			if !valid {
				t.Errorf("unexpected %s %s %+v", name, f.Rule.ID, f.Witness)
			}
		}
	}
	for _, lang := range []string{"go", "py"} {
		if counts[lang+"/T307"] != 1 {
			t.Errorf("missing %s: %v", lang, counts)
		}
	}
	if len(r.Run.Unsupported) < 4 {
		t.Errorf("expected unsupported notices for rs/js/ts/tsx, got %+v", r.Run.Unsupported)
	}
	probe, err := query.Compile([]query.Source{{Name: "pattern-message.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XPatternMessage
  title: Pattern message probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      fact: [check_variant, item, pattern_message]
  witness: source_span
  risk: Probe
  advice: Probe
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	pr, err := engine.Scan(probe, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	pmCounts := map[string]int{}
	for _, g := range pr.Groups {
		for _, f := range g.Findings {
			if strings.ToLower(g.Test) != "message" {
				t.Errorf("unexpected pattern_message on %s", g.Test)
			}
			pmCounts[g.Language+"/"+f.Rule.ID]++
		}
	}
	if pmCounts["js/XPatternMessage"]+pmCounts["ts/XPatternMessage"]+pmCounts["tsx/XPatternMessage"] != 3 {
		t.Error(pmCounts)
	}
}
