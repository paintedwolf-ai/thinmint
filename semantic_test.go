package main

import (
	"slices"
	"strconv"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// Keep the expected distinctions in the source fixture. Each file is an
// independent set of sibling cases, but they all use the same implementation.
func TestEvidenceRequiresAnUnprotectedDistinction(t *testing.T) {
	const lib = `def scale(n):
    return n*2

def label(s):
    return s+'!'

def changed(n):
    return n+offset

def equal(x,y):
    return x==y
`
	src := map[string]string{"lib.py": lib}
	cases := []struct {
		name, code  string
		want, avoid []string
	}{
		{"oracles", `def test_predicate():
    assert equal(scale(4),8)
def test_size():
    assert len(label("red"))>1
def test_truth():
    assert scale(4)
`, nil, []string{"T633"}},
		{"range", `def test_floor():
    assert scale(4)>3
`, []string{"T633"}, nil},
		{"singleton", `def test_exact():
    x=scale(4)
    assert x>=8
    assert x<9
`, nil, []string{"T633"}},
		{"opposed", `def test_left():
    assert scale(-1)<0
def test_right():
    assert scale(1)>0
`, nil, []string{"T633", "T308"}},
		{"literal", `def test_left():
    assert scale(17)==34
def test_right():
    assert scale(18)==36
`, nil, []string{"T633", "T308", "T648"}},
		{"state", `def test_state():
    assert changed(1)==changed(1)
def test_other():
    assert changed(1)==changed(1)
`, nil, []string{"T605"}},
		{"echo", `def test_echo():
    result=label("red")
    assert "red" in result
    assert scale(3)==6
`, []string{"T307"}, nil},
		{"guarded", `def test_echo():
    result=label("red")
    alias=result
    assert "red" in alias
    assert result=="red!"
`, nil, []string{"T307"}},
		{"independent", `def test_calls():
    x=scale(3)
    assert x==scale(3)
    assert x==6
`, nil, []string{"T605"}},
		{"mixed_subjects", `def test_negative():
    assert scale(-1)<0
    assert label("a")=="a!"
def test_positive():
    assert scale(1)>0
`, nil, []string{"T633"}},
	}
	for _, c := range cases {
		src["test_"+c.name+".py"] = "from lib import scale,label,changed,equal\n" + c.code
	}
	scanRevisions(t, src, src)
	p := bundledPlanForTests(t)
	report, err := engine.Scan(p, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := "test_" + c.name + ".py"
			var hits []string
			analyzed := slices.ContainsFunc(report.Diagnostics, func(d engine.Diagnostic) bool { return d.Declaration.Path == path })
			for _, g := range report.Groups {
				if g.Declaration.Path != path {
					continue
				}
				for _, f := range g.Findings {
					hits = append(hits, f.Rule.ID)
				}
			}
			if !analyzed {
				t.Fatal("declarations not found")
			}
			for _, id := range c.want {
				if !slices.Contains(hits, id) {
					t.Errorf("missing %s among %v", id, hits)
				}
			}
			for _, id := range c.avoid {
				if slices.Contains(hits, id) {
					t.Errorf("unsupported claim %s among %v", id, hits)
				}
			}
		})
	}
}

func TestIterationEvidenceDistinguishesCapturedAndLoadedData(t *testing.T) {
	fixtures := map[string]string{
		"typed.test.ts": `const fixed = ["apple","pear"]
 it("fixed",()=>{for (const fruit of fixed) expect(fruit).toContain("a")})
 it("external",()=>{const rows=JSON.parse(read()) as {id:string}[]; for(const item of rows) expect(item.id).toBe("a")})
 it("guarded",()=>{const rows=JSON.parse(read()) as {id:string}[]; expect(rows.length).toBeGreaterThan(0); for(const item of rows) expect(item.id).toBe("a")})`,
	}
	scanRevisions(t, fixtures, fixtures)
	p := bundledPlanForTests(t)
	report, err := engine.Scan(p, engine.Options{Rules: []string{"T621"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Run.Tests != 0 || len(report.Groups) != 0 {
		t.Fatalf("expected 0 tests and 0 findings for TypeScript, got tests=%d groups=%+v", report.Run.Tests, report.Groups)
	}
	requireUnsupportedSurfaces(t, report.Run.Unsupported, "ts")
}

func TestConstantAcrossDirectChecks(t *testing.T) {
	files := map[string]string{
		"prod.py": "def score(x):\n    return x\n\ndef other(x):\n    return x\n",
		"prod.go": "package scores\nfunc Score(x int) int {return x}\nfunc Other(x int) int {return x}\n",
	}
	for name, peer := range map[string]string{
		"branch":      "x = score(-3)\n    if x is not None:\n        assert x < 0",
		"item":        "assert score(4) in [4, 5]",
		"type":        "assert isinstance(score('day'), str)",
		"independent": "x = other(-3)\n    if x is not None:\n        assert x < 0",
		"reversed":    "assert 4 == score(4)",
	} {
		files["test_"+name+".py"] = "from prod import score, other\n\ndef test_boundary():\n    assert score(3) >= 0\n\ndef test_peer():\n    " + peer + "\n"
	}
	for name, peer := range map[string]string{
		"Branch":      "x:=Score(-3); if x!=1 {if x>=0 {t.Fatal()}}",
		"Item":        "if !slices.Contains([]int{4,5},Score(4)) {t.Fatal()}",
		"Independent": "x:=Other(-3); if x!=1 {if x>=0 {t.Fatal()}}",
		"Reversed":    "if 4!=Score(4) {t.Fatal()}",
	} {
		imports := "import \"testing\""
		if name == "Item" {
			imports = `import ("testing";"slices")`
		}
		files[name+"_test.go"] = "package scores\n" + imports + "\nfunc Test" + name + "(t *testing.T){if Score(3)<0 { t.Fatal() }}\nfunc TestPeer" + name + "(t *testing.T){" + peer + "}\n"
	}
	r := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Rules: []string{"T633"}})
	if len(r.Run.Errors) != 0 || r.Run.Tests != 18 || r.Run.Checks != 18 {
		t.Fatalf("tests=%d checks=%d errors=%v", r.Run.Tests, r.Run.Checks, r.Run.Errors)
	}
	want := map[string]bool{"test_independent.py": false, "test_reversed.py": true, "Independent_test.go": false, "Reversed_test.go": true}
	for _, g := range r.Groups {
		w := g.Findings[0].Witness
		requireFour, ok := want[g.Declaration.Path]
		if !ok || w == nil || !w.Validated || w.Type != "number" {
			t.Fatalf("unexpected witness for %s: %+v", g.Declaration.Path, w)
		}
		n, err := strconv.ParseInt(w.Value, 10, 64)
		if err != nil || n < 0 || requireFour && n != 4 {
			t.Errorf("unexpected answer for %s: %+v", g.Declaration.Path, w)
		}
		delete(want, g.Declaration.Path)
	}
	if len(want) != 0 {
		t.Errorf("missing witnesses %v", want)
	}
}
