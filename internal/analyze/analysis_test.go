package analyze

import (
	"slices"
	"testing"
)

func analyzeFiles(t *testing.T, files map[string]string) Report {
	t.Helper()
	p := parsers{}
	defer p.close()
	var units []unit
	tracked := map[string]bool{}
	for path, data := range files {
		tracked[path] = true
		if language(path) == "" {
			continue
		}
		s := source{path, language(path), []byte(data)}
		tree, err := p.parse(s)
		if err != nil {
			t.Fatal(err)
		}
		if tree.RootNode().HasError() {
			t.Fatal(tree.RootNode().ToSexp())
		}
		units = append(units, s.discover(tree.RootNode())...)
		tree.Close()
	}
	var r Report
	r.evaluate(units, tracked)
	return r
}
func ids(r Report) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.Rule)
	}
	slices.Sort(out)
	return out
}

func TestTrackedInputAndProducedArtifact(t *testing.T) {
	r := analyzeFiles(t, map[string]string{
		"p/real.go": "package p",
		"p/read_test.go": `package p
func check(t *testing.T, src string) {
 if !strings.Contains(src, "run()") { t.Fatal("missing") }
}
func TestSource(t *testing.T) {
 raw, err := os.ReadFile("real.go")
 if err != nil { t.Fatal(err) }
 check(t, string(raw))
}
func TestArtifact(t *testing.T) {
 file := filepath.Join(t.TempDir(),"real.go")
 raw, _ := os.ReadFile(file)
 check(t, string(raw))
}`})
	if !slices.Equal(ids(r), []string{"T101"}) || r.Findings[0].Test != "TestSource" || r.Findings[0].Line != 8 {
		t.Fatalf("%+v", r)
	}
}
func TestEquivalentChecksAcrossFrameworks(t *testing.T) {
	cases := map[string]string{
		"a_test.go": `package p
func TestEq(t *testing.T) { if x != x { t.Fatal("difference") } }`,
		"test_a.py":  "def test_eq():\n    assert x == x\n",
		"a.spec.ts":  `test("eq", () => { expect(x).toBe(x); });`,
		"a.test.tsx": `it("eq", () => { render(<App/>); expect(x).toEqual(x); });`,
		"a.test.js":  `test("eq", () => { assert.strictEqual(x, x); });`,
		"src/lib.rs": `#[test] fn eq(){ assert_eq!(x, x, "reason"); }`,
	}
	for file, code := range cases {
		t.Run(file, func(t *testing.T) {
			r := analyzeFiles(t, map[string]string{file: code})
			if r.Tests != 1 || !slices.Equal(ids(r), []string{"T404"}) {
				t.Fatalf("%+v", r)
			}
		})
	}
}
func TestAssertionScope(t *testing.T) {
	r := analyzeFiles(t, map[string]string{"a.test.ts": `
 test("mock only",()=>{ send.mockReturnValue("ok!");expect(send()).toBe("ok!") })
 test("effect",()=>{ expect(send).toHaveBeenCalled();expect(state.sent).toBe(true) })
 test("mock calls",()=>{ expect(send).toHaveBeenCalled() })
 test("circular",()=>{const want = renderCode(input);const got = renderCode(input);expect(got).toEqual(want)})
 test("copy",()=>{expect(error.message).toBe("wrong argument")})
 test("echo",()=>{const out = format("ABC");expect(out).toContain("ABC")})
 `})
	if !slices.Equal(ids(r), []string{"T201", "T301", "T302", "T303", "T304"}) {
		t.Fatalf("%+v", r)
	}
}
func TestFamiliesPreserveExamples(t *testing.T) {
	r := analyzeFiles(t, map[string]string{"test_calc.py": `
def test_first():
    assert calc("one") == 1
def test_other():
    assert calc("one") == 1
def test_second():
    assert calc("two") == 2
def test_third():
    assert calc("three") == 3
`})
	if !slices.Equal(ids(r), []string{"T402", "T403"}) {
		t.Fatalf("%+v", r)
	}
}

func TestEchoNeedsAnIndependentArgument(t *testing.T) {
	r := analyzeFiles(t, map[string]string{"test_fmt.py": `
def test_echo():
    msg = render(options(), "abc")
    assert "abc" in msg
def test_nested():
    msg = render(load("abc"))
    assert "abc" in msg
def test_negative():
    msg = render("abc")
    assert "abc" not in msg
`})
	if !slices.Equal(ids(r), []string{"T301"}) || r.Findings[0].Test != "test_echo" {
		t.Fatalf("%+v", r)
	}
}
