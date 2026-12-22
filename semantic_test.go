package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
`, nil, []string{"T633", "T308", "T403", "T643"}},
		{"literal", `def test_left():
    assert scale(17)==34
def test_right():
    assert scale(18)==36
`, nil, []string{"T402", "T403", "T642", "T643", "T644", "T308"}},
		{"exact", `def test_left():
    assert scale(3)==6
def test_duplicate():
    assert scale(3)==6
`, []string{"T402", "T642"}, nil},
		{"state", `def test_state():
    assert changed(1)==changed(1)
def test_other():
    assert changed(1)==changed(1)
`, nil, []string{"T605", "T402", "T642"}},
		{"different_setup", `def test_left():
    init(1)
    assert scale(3)==6
def test_right():
    init(2)
    assert scale(3)==6
`, nil, []string{"T402", "T642"}},
		{"echo", `def test_echo():
    result=label("red")
    assert "red" in result
    assert scale(3)==6
`, []string{"T310"}, nil},
		{"guarded", `def test_echo():
    result=label("red")
    alias=result
    assert "red" in alias
    assert result=="red!"
`, nil, []string{"T310", "T301", "T307"}},
		{"independent", `def test_calls():
    x=scale(3)
    assert x==scale(3)
    assert x==6
`, nil, []string{"T605"}},
		{"mutated", `def test_effect():
    x=scale(3)
    assert x==6
    emit(x)
    assert x==6
`, nil, []string{"T631", "T632"}},
		{"mixed_subjects", `def test_negative():
    assert scale(-1)<0
    assert label("a")=="a!"
def test_positive():
    assert scale(1)>0
`, nil, []string{"T633"}},
		{"unrelated", `def test_first():
    assert scale(1)==2
def test_second():
    assert scale(3)==6
def test_fourth():
    assert scale(3)==6
def test_third():
    assert scale(3)==6
`, []string{"T402"}, nil},
	}
	for _, c := range cases {
		src["test_"+c.name+".py"] = "from lib import scale,label,changed,equal\n" + c.code
	}
	scanRevisions(t, src, src)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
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
					if g.Test == "test_first" && f.Rule.ID == "T402" {
						t.Error("unrelated case used as family anchor")
					}
				}
			}
			if c.name == "unrelated" {
				count := 0
				for _, g := range report.Groups {
					if g.Declaration.Path != path {
						continue
					}
					for _, f := range g.Findings {
						if f.Rule.ID == "T402" {
							count++
							if len(f.Related) < 2 {
								t.Error("missing duplicate declarations")
							}
						}
					}
				}
				if count != 1 {
					t.Errorf("got %d duplicate reports for one set", count)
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
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	report, err := engine.Scan(p, engine.Options{Rules: []string{"T621"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Run.Tests != 3 || len(report.Groups) != 1 || report.Groups[0].Test != "external" {
		t.Fatalf("unexpected loop witnesses %+v", report.Groups)
	}
}

func TestSearchProvenance(t *testing.T) {
	// The parsed value controls exercise the same file read without checking raw text.
	files := map[string]string{
		"data.txt": "name=bird",
		"test_search.py": `def test_search():
    raw=Path("data.txt").read_text()
    assert re.search("name",raw.strip()[:10])
def test_parsed():
    assert "name" in parse(Path("data.txt").read_text())
`,
		"search_test.go": `package p
func TestSearch(t *testing.T){ raw,err:=os.ReadFile("data.txt"); if err!=nil{ t.Fatal(err) }; if !strings.Contains(strings.TrimSpace(string(raw)), "name"){ t.Fatal() } }
func TestParsed(t *testing.T){ raw,_:=os.ReadFile("data.txt"); if !strings.Contains(parse(raw), "name"){t.Fatal()} }`,
		"check.rs": `#[test] fn search(){let raw=std::fs::read_to_string("data.txt").unwrap();assert!(raw.trim().contains("name"));}
#[test] fn parsed(){let raw=std::fs::read_to_string("data.txt").unwrap();assert!(parse(raw).contains("name"));}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["search.test."+ext] = `it("search",()=>{const raw=readFileSync("data.txt","utf8"); expect(raw.slice(0,10)).toMatch(/name/)})
it("parsed",()=>{const raw=readFileSync("data.txt","utf8"); expect(parse(raw)).toMatch(/name/)})`
	}
	scanRevisions(t, files, files)
	p, err := query.Compile([]query.Source{{Name: "tracked-read.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XTrackedRead
  title: Tracked read check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - any:
        - fact: [check_operator, item, contains]
        - fact: [check_operator, item, pattern]
      - fact: [tracked_read, item.subject]
  witness: source_span
  risk: Tracked read probe
  advice: Probe only
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Severity: "low", Diagnostics: true, Rules: []string{"XTrackedRead"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Diagnostics) != 12 {
		t.Fatalf("missing declarations %+v", r.Diagnostics)
	}
	for _, u := range r.Diagnostics {
		want := slices.Contains([]string{"test_search", "TestSearch", "search"}, u.Test)
		if slices.ContainsFunc(r.Groups, func(g *engine.Group) bool { return g.Test == u.Test && g.Declaration == u.Declaration }) != want {
			t.Errorf("unexpected search classification %+v", u)
		}
	}
}
