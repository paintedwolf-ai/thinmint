package analyze

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestEmptyWitnessAcrossAdapters(t *testing.T) {
	cases := map[string][2]string{
		"a_test.go": {`package p
func TestFilter(t *testing.T){out:=filter();if strings.Contains(out,"secret"){t.Fatal(out)}`, `if !strings.Contains(out,"public"){t.Fatal(out)}`},
		"test_a.py": {"def test_filter():\n    out = filter()\n    assert 'secret' not in out\n", "    assert 'public' in out"},
		"a.test.js": {`it("filter",()=>{const out=filter();expect(out).not.toContain("secret");`, `expect(out).toContain("public");`},
		"a.test.ts": {`test("filter",()=>{const out:string=filter();expect(out).not.toContain("secret");`, `expect(out).toContain("public");`},
		"lib.rs":    {`#[test] fn filter_test(){let out=filter(); assert!(!out.contains("secret"));`, `assert!(out.contains("public"));`},
	}
	for path, parts := range cases {
		t.Run(path, func(t *testing.T) {
			end := map[string]string{"go": "\n}", "rs": "}", "js": "})", "ts": "})"}[language(path)]
			for i, extra := range []string{"", parts[1]} {
				r := analyzeFiles(t, map[string]string{path: parts[0] + "\n" + extra + end})
				found := false
				for _, f := range r.Findings {
					if f.Rule == "T306" && f.Witness != nil && *f.Witness == "" && f.Severity == "medium" {
						found = true
					}
				}
				if found != (extra == "") || r.Checks != 1+i {
					t.Fatalf("extra=%q, checks=%d, rules=%v", extra, r.Checks, ids(r))
				}
			}
		})
	}
}

func TestVariantConstraints(t *testing.T) {
	base := `def test_one():
    assert "left" in render("a")
def test_two():
    assert "right" in render("b")
`
	for _, extra := range []string{"", `def test_three():
    assert "right" not in render("c")
`, `def test_three():
    assert render("c") == "left"
`} {
		r := analyzeFiles(t, map[string]string{"test_a.py": base + extra})
		count := 0
		for _, f := range r.Findings {
			if f.Rule == "T308" {
				count++
				if f.Witness == nil || *f.Witness != "left\nright" || len(f.Related) != 1 {
					t.Fatal(f)
				}
			}
		}
		if extra == "" && count != 2 || extra != "" && count != 0 {
			t.Fatalf("extra=%q, rules=%v", extra, ids(r))
		}
	}
}

func TestArgumentWitness(t *testing.T) {
	r := analyzeFiles(t, map[string]string{"test_a.py": `
def test_echo():
    out = transform("left right")
    assert "left" in out
    assert "right" in out
def test_conflict():
    out = transform("left right")
    assert "left" in out
    assert "right" not in out
def test_mixed():
    out = transform("left right")
    assert "left" in out
    assert len(out) == 4
`})
	hits := 0
	for _, f := range r.Findings {
		if f.Witness != nil {
			hits++
			if f.Rule != "T307" || f.Test != "test_echo" || *f.Witness != "left right" {
				t.Fatal(f)
			}
		}
	}
	if hits != 1 {
		t.Fatal(ids(r))
	}
}

func TestPatternComposition(t *testing.T) {
	spec := *Default.Rules["T306"]
	spec.ID = "custom"
	spec.All = []string{"contains", "excludes"}
	spec.Require = []string{"excludes"}
	spec.Substitute = "constant"
	compile := func() (pattern, error) {
		data, err := json.Marshal([]pattern{spec})
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := Compile(data)
		if err != nil {
			return pattern{}, err
		}
		return *parsed.Rules[spec.ID], nil
	}
	rule, err := compile()
	if err != nil {
		t.Fatal(err)
	}
	g := []probe{{checks: []constraint{{"contains", "good"}}}}
	if _, _, ok := rule.match(g); ok {
		t.Fatal("missing required exclusion")
	}
	g[0].checks = append(g[0].checks, constraint{"excludes", "bad"})
	if v, _, ok := rule.match(g); !ok || v != "good" {
		t.Fatal(v, ok)
	}
	spec.Require = []string{"equal"}
	if _, err := compile(); err == nil {
		t.Fatal("accepted unsatisfiable selector")
	}
}

func TestIndependentCatalogAcrossAdapters(t *testing.T) {
	catalog, err := Compile([]byte(`[{
 "id":"shared","scope":"assertion","severity":"medium",
 "when":[["equal","same_identifier"],["contains","argument_matches"]],
 "thin":true,"title":"Same input","evidence":"Observed {left}",
 "risk":"shared","advice":"inspect"
 }]`))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"a_test.go": `package p
func TestValue(t *testing.T){if x!=x{ t.Fatal() }}`,
		"test_a.py": "def test_value():\n    assert x == x\n",
		"a.test.js": `it("value",()=>expect(x).toBe(x))`,
		"a.test.ts": `test("value",()=>expect(x).toEqual(x))`,
		"lib.rs":    `#[test] fn value(){assert_eq!(x,x);}`,
	}
	for path, code := range cases {
		r := analyzeWith(t, catalog, map[string]string{path: code})
		if len(r.Findings) != 1 || r.Findings[0].Rule != "shared" || r.Findings[0].Evidence != "Observed x" || r.Findings[0].Severity != "medium" {
			t.Fatalf("%s: %+v", path, r)
		}
	}
	if Default.Rules["shared"] != nil {
		t.Fatal("custom rule leaked into default catalog")
	}
}

func TestBindingIdentityAndMutation(t *testing.T) {
	r := analyzeFiles(t, map[string]string{"a.test.ts": `
 test("alias",()=>{const result=run(); const alias=result; expect(result).toBe(alias)})
 test("repeat",()=>{const a=run();const b=run();expect(a).toBe(b)})
 test("counter",()=>{let count=read();const before=count;const cb=()=>count++;cb();expect(count).toBe(before)})
 test("empty",()=>expect(render()).toContain(""))
 test("identity",()=>expect(format("ok")).toBe("ok"))
 test("qualified",()=>expect(mock).toHaveBeenCalledWith(42))
 test("bare",()=>expect(mock).toHaveBeenCalled())
 test("present",()=>expect(find("item")).toBeTruthy())
 test("mixed",()=>{expect(find("item")).toBeTruthy();expect(status).toBe(42)})
 `})
	got := map[string]string{}
	for _, f := range r.Findings {
		if f.Verdict != "cluster" {
			got[f.Test] = f.Rule + " " + f.Verdict
		}
	}
	want := map[string]string{"alias": "T406 thin-test", "repeat": "T302 observation", "empty": "T407 thin-test", "identity": "T309 observation", "qualified": "T304 observation", "bare": "T304 observation", "present": "T103 presence-only", "mixed": "T103 observation"}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTrackedPathComposition(t *testing.T) {
	r := analyzeFiles(t, map[string]string{
		"lib/manifest": "value",
		"lib/tests/test_files.py": `
def test_read():
    path = pathlib.Path("..", "manifest")
    assert "value" in path.read_text()
def test_relative():
    folder = pathlib.Path(__file__).resolve().parent
    assert "value" in (folder / ".." / "manifest").read_text(encoding="utf-8")
def test_dynamic():
    path = pathlib.Path(tmp(), "manifest")
    assert "value" in path.read_text()
`})
	if len(r.Findings) != 3 || r.Findings[0].Rule != "T101" || r.Findings[1].Rule != "T101" || r.Findings[2].Rule != "T201" {
		t.Fatal(ids(r))
	}
}

func TestPresenceAndMembershipMustShareASubject(t *testing.T) {
	cases := map[string]string{
		"a_test.go": `package p
func TestCheck(t *testing.T){if result==nil || !strings.Contains(result.Text(),"abc"){t.Fatal()}}`,
		"test_a.py": "def test_check():\n    assert result is not None\n    assert 'abc' in result.text\n",
		"a.test.js": `it("check",()=>{expect(result).toBeDefined();expect(result.text).toContain("abc")})`,
		"a.test.ts": `it("check",()=>{expect(result).toBeDefined();expect(result.text).toContain("abc")})`,
	}
	for path, code := range cases {
		t.Run(path, func(t *testing.T) {
			r := analyzeFiles(t, map[string]string{path: code})
			if !slices.Contains(ids(r), "T202") {
				t.Fatal(ids(r))
			}
			different := strings.ReplaceAll(code, "result.", "other.")
			r = analyzeFiles(t, map[string]string{path: different})
			if slices.Contains(ids(r), "T202") {
				t.Fatal(ids(r))
			}
		})
	}
	r := analyzeFiles(t, map[string]string{"test_a.py": "def test_check():\n    assert result is not None\n    assert 'abc' in result.text\n    assert result.code == 42\n"})
	if slices.Contains(ids(r), "T202") {
		t.Fatal(ids(r))
	}
}
