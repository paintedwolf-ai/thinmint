package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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
		"prod.py": `def convert(s: str) -> str:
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
	requireUnsupportedSurfaces(t, r.Run.Unsupported, "rs", "js", "ts", "tsx")
}

func TestSpreadArgumentWitness(t *testing.T) {
	for _, tc := range []struct {
		args      string
		unchanged bool
	}{
		{"word", true},
		{"*word", false}, // Neither character could pass the substring check.
		{"word, *suffix", true},
	} {
		t.Run(tc.args, func(t *testing.T) {
			report := lossScan(t, nil, map[string]string{
				"shop.py":      "def tag(*parts): return ''.join(parts) + '!'\n",
				"test_shop.py": "from shop import tag\ndef test_tag():\n    word = 'ab'\n    suffix = ['c']\n    assert 'ab' in tag(" + tc.args + ")\n",
			})
			if report.Run.Tests != 1 || hasRule(report, "T307") != tc.unchanged {
				t.Fatalf("expected unchanged argument claim = %t for one test, got %d tests and %+v", tc.unchanged, report.Run.Tests, report.Groups)
			}
			for _, g := range report.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T307" && (f.Witness == nil || f.Witness.Value != "ab" || !f.Witness.Validated) {
						t.Fatalf("expected validated input ab, got %+v", f.Witness)
					}
				}
			}
		})
	}
}
