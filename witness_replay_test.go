package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// replayCase names one test of an inert fixture. Shown lists the value T703
// may offer. Withheld expects a warning that names the blocking operation.
type replayCase struct {
	path, test string
	shown      []string
	withheld   bool
}

func webReplayFixture(ext string) (map[string]string, []replayCase) {
	path := "web_" + ext + "/shape.test." + ext
	return map[string]string{
			"web_" + ext + "/prod." + ext: "export function compute(x) { return \"ok\"; }\nexport function count(x) { return 3; }\n",
			path: `import { compute, count } from "./prod";
test("wrapper class", () => { const r = compute(1); expect(r).toBeInstanceOf(String); });
test("text type", () => { const r = compute(1); expect(typeof r).toBe("string"); });
test("number type", () => { const n = count(1); expect(typeof n).toBe("number"); });
test("unresolved", () => { const n = count(1); expect(typeof n).toBe("number"); verifyElsewhere(n); });
`}, []replayCase{
			{path: path, test: "wrapper class"},
			{path: path, test: "text type", shown: []string{""}},
			{path: path, test: "number type", shown: []string{"0"}},
			{path: path, test: "unresolved"},
		}
}

// An array that is only sized admits an empty one, unless an element is read.
func arrayReplayFixture(ext string) (map[string]string, []replayCase) {
	path := "array_" + ext + "/list.test." + ext
	return map[string]string{
			"array_" + ext + "/prod." + ext: "export function list(x: number): string[] { return [\"a\", \"b\"]; }\n",
			path: `import { list } from "./prod";
test("size bound", () => { const r = list(1); expect(r.length).toBeGreaterThanOrEqual(0); });
test("size bound and member read", () => { const r = list(1); expect(r.length).toBeGreaterThanOrEqual(0); const n = r[0].length; });
test("size bound and other read", () => { const r = list(1); const s = ["a"]; expect(r.length).toBeGreaterThanOrEqual(0); const n = s[0].length; });
test("size bound and unresolved", () => { const r = list(1); expect(r.length).toBeGreaterThanOrEqual(0); verifyElsewhere(r); });
`}, []replayCase{
			{path: path, test: "size bound", shown: []string{"[]"}},
			{path: path, test: "size bound and member read", withheld: true},
			{path: path, test: "size bound and other read", shown: []string{"[]"}},
			{path: path, test: "size bound and unresolved"},
		}
}

func replayFixtures() (map[string]string, []replayCase) {
	files := map[string]string{
		"py/prod.py": "def compute(x):\n    return \"ok\"\n\ndef ratio(x):\n    return x / 2\n\ndef flag(x):\n    return unknown(x)\n\ndef take(x, f):\n    f(x)\n    return \"ok\"\n",
		"py/test_shape.py": `from prod import compute, ratio, flag, take

def test_float():
    r = ratio(1)
    assert isinstance(r, float)

def test_float_present():
    r = ratio(1)
    assert r is not None
    assert isinstance(r, float)

def test_int():
    r = flag(1)
    assert isinstance(r, int)

def test_int_not_float():
    r = flag(1)
    assert isinstance(r, int)
    assert not isinstance(r, float)

def test_int_and_float():
    r = flag(1)
    assert isinstance(r, int)
    assert isinstance(r, float)

def test_bool_not_int():
    r = flag(1)
    assert isinstance(r, bool)
    assert not isinstance(r, int)

def test_bool_not_float():
    r = flag(1)
    assert isinstance(r, bool)
    assert not isinstance(r, float)

def test_subscript():
    r = compute(1)
    assert isinstance(r, str)
    first = r[0]

def test_subscript_other():
    r = compute(1)
    s = "x"
    assert isinstance(r, str)
    first = s[0]

def check_text(v):
    assert isinstance(v, str)

def check_first(v):
    assert isinstance(v, str)
    first = v[0]

def test_helper():
    r = compute(1)
    check_text(r)

def test_helper_subscript():
    r = compute(1)
    check_first(r)

def test_unresolved():
    r = ratio(1)
    assert isinstance(r, float)
    verify_elsewhere(r)

def test_unresolved_other():
    r = ratio(1)
    assert isinstance(r, float)
    x = derive_elsewhere(2)

def test_unpack():
    r = compute(1)
    assert isinstance(r, str)
    a, b = r

def test_bitwise_float():
    r = ratio(1)
    assert isinstance(r, float)
    n = r & 1

def test_bitwise_text():
    r = compute(1)
    assert isinstance(r, str)
    n = r & 1

def test_bitwise_other():
    r = ratio(1)
    m = 3
    assert isinstance(r, float)
    n = m & 1

def test_closure_argument():
    r = compute(lambda: 1)
    assert isinstance(r, str)

def read_first(v):
    n = v[0]

def test_callback_once():
    r = take("ok", read_first)
    assert isinstance(r, str)

def test_callback_reused():
    r = take("ok", read_first)
    assert isinstance(r, str)
    read_first(r)

def test_callback():
    r = compute(1)
    assert isinstance(r, str)
    print(lambda: r[0])

def test_unresolved_input():
    seed = lambda: 1
    r = compute(derive_elsewhere(seed))
    assert isinstance(r, str)

def test_unresolved_receiver():
    r = compute(derive_elsewhere(1))
    assert isinstance(r, str)
    seed = derive_elsewhere(lambda: r)
`,
		"php/src/Calc.php": `<?php
class Calc {
  public static function raw(int $x) { return $x / 2; }
  public static function logged($x) { note(Level::class); return $x / 2; }
  public static function first($x) { $n = $x[0]; return "ok"; }
}
`,
		"php/tests/ShapeTest.php": `<?php
use PHPUnit\Framework\TestCase;
class ShapeTest extends TestCase {
  public function testFloat() { $r = Calc::raw(1); $this->assertIsFloat($r); }
  public function testProducerUnknown() { $r = Calc::logged(1); $this->assertIsFloat($r); }
  public function testOwnUnknown() { $r = Calc::raw(1); $this->assertIsFloat($r); $n = Level::class; }
  public function testProducerCalledOnResult() { $r = Calc::first("ok"); $this->assertIsString($r); Calc::first($r); }
  public function testProducerCalledOnOther() { $r = Calc::first("ok"); $this->assertIsString($r); }
  public function testInt() { $r = Calc::raw(1); $this->assertIsInt($r); }
  public function testIntAndFloat() { $r = Calc::raw(1); $this->assertIsInt($r); $this->assertIsFloat($r); }
  public function testUnresolved() { $r = Calc::raw(1); $this->assertIsFloat($r); verifyElsewhere($r); }
}
`,
		"goshape/prod.go": "package goshape\n\nfunc items(x int) []string { return []string{\"a\", \"b\"} }\n\nfunc both(x int) ([]string, error) { return []string{\"a\"}, nil }\n",
		"goshape/shape_test.go": `package goshape

import "testing"

func TestIndex(t *testing.T) {
	r := items(1)
	if r == nil {
		t.Fatal("bad")
	}
	_ = r[1]
}
func TestIndexOther(t *testing.T) {
	r := items(1)
	s := []string{"a", "b"}
	if r == nil {
		t.Fatal("bad")
	}
	_ = s[1]
}
func TestSecondResult(t *testing.T) {
	r, err := both(1)
	if r == nil {
		t.Fatal("bad")
	}
	_ = err
}
func TestIndexUnresolved(t *testing.T) {
	r := items(1)
	if r == nil {
		t.Fatal("bad")
	}
	verifyElsewhere(t, r)
}
`,
	}
	const py, php, goTest = "py/test_shape.py", "php/tests/ShapeTest.php", "goshape/shape_test.go"
	cases := []replayCase{
		{path: py, test: "test_float", shown: []string{"0.5"}},
		{path: py, test: "test_float_present", shown: []string{"0.5"}},
		{path: py, test: "test_int", shown: []string{"0"}},
		{path: py, test: "test_int_not_float", shown: []string{"0"}},
		{path: py, test: "test_int_and_float"},
		{path: py, test: "test_bool_not_int"},
		{path: py, test: "test_bool_not_float", shown: []string{"false"}},
		{path: py, test: "test_subscript", withheld: true},
		{path: py, test: "test_subscript_other", shown: []string{""}},
		{path: py, test: "test_helper", shown: []string{""}},
		{path: py, test: "test_helper_subscript", withheld: true},
		{path: py, test: "test_unresolved"},
		{path: py, test: "test_unresolved_other", shown: []string{"0.5"}},
		{path: py, test: "test_unpack"},
		{path: py, test: "test_bitwise_float", withheld: true},
		{path: py, test: "test_bitwise_text", withheld: true},
		{path: py, test: "test_bitwise_other", shown: []string{"0.5"}},
		{path: py, test: "test_closure_argument", shown: []string{""}},
		{path: py, test: "test_callback", withheld: true},
		{path: py, test: "test_callback_once", shown: []string{""}},
		{path: py, test: "test_callback_reused", withheld: true},
		{path: py, test: "test_unresolved_input", shown: []string{""}},
		{path: py, test: "test_unresolved_receiver", withheld: true},
		{path: php, test: "ShapeTest::testFloat", shown: []string{"0.5"}},
		{path: php, test: "ShapeTest::testProducerUnknown", shown: []string{"0.5"}},
		{path: php, test: "ShapeTest::testOwnUnknown", withheld: true},
		{path: php, test: "ShapeTest::testProducerCalledOnResult", withheld: true},
		{path: php, test: "ShapeTest::testProducerCalledOnOther", shown: []string{""}},
		{path: php, test: "ShapeTest::testInt", shown: []string{"0"}},
		{path: php, test: "ShapeTest::testIntAndFloat"},
		{path: php, test: "ShapeTest::testUnresolved"},
		{path: goTest, test: "TestIndex", withheld: true},
		{path: goTest, test: "TestIndexOther", shown: []string{"[]"}},
		{path: goTest, test: "TestSecondResult", shown: []string{"[]"}},
		{path: goTest, test: "TestIndexUnresolved"},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		webFiles, webCases := webReplayFixture(ext)
		for path, src := range webFiles {
			files[path] = src
		}
		cases = append(cases, webCases...)
		if ext == "js" {
			continue
		}
		arrayFiles, arrayCases := arrayReplayFixture(ext)
		for path, src := range arrayFiles {
			files[path] = src
		}
		cases = append(cases, arrayCases...)
	}
	return files, cases
}

func TestWitnessSurvivesEveryOperationOnTheResult(t *testing.T) {
	files, cases := replayFixtures()
	report := lossScan(t, nil, supported(t, files))
	shown := map[string][]string{}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T703" {
				continue
			}
			key := g.Declaration.Path + "\x00" + g.Test
			if f.Witness == nil || !f.Witness.Validated {
				t.Errorf("%s %s: T703 shown without a validated witness", g.Declaration.Path, g.Test)
				continue
			}
			if v := f.Witness.ValidatedValue; !slices.Contains(shown[key], v) {
				shown[key] = append(shown[key], v)
			}
		}
	}
	tests := map[string]engine.Diagnostic{}
	for _, d := range report.Diagnostics {
		tests[d.Declaration.Path+"\x00"+d.Test] = d
	}
	for _, tc := range cases {
		if whereOn(t, tc.path, tc.test) == nil {
			continue
		}
		t.Run(tc.path+"/"+tc.test, func(t *testing.T) {
			key := tc.path + "\x00" + tc.test
			d, ok := tests[key]
			if !ok {
				t.Fatal("declaration was not discovered")
			}
			if !slices.Equal(shown[key], tc.shown) {
				t.Fatalf("witnesses = %q, want %q; causes %+v", shown[key], tc.shown, d.Causes)
			}
			prefix := fmt.Sprintf("%s:%d: T703 withheld: ", tc.path, d.Declaration.Line)
			warned := slices.ContainsFunc(report.Run.Warnings, func(w string) bool { return strings.HasPrefix(w, prefix) })
			if warned != tc.withheld {
				t.Fatalf("withheld warning = %v, want %v; warnings %q", warned, tc.withheld, report.Run.Warnings)
			}
		})
	}
}

// T701 replays a result together with its fields.
func TestFieldWitnessSurvivesEveryOperationOnTheResult(t *testing.T) {
	const path = "shape.test.js"
	const checks = `const p = read(1); expect(typeof p).toBe("object"); expect(typeof p.name).toBe("string"); `
	report := lossScan(t, nil, map[string]string{
		"prod.js": "export function read(x) { return parse(x); }\n",
		path: `import { read } from "./prod";
test("only types", () => { ` + checks + `});
test("item read", () => { ` + checks + `const first = p.items[0]; });
test("other item read", () => { ` + checks + `const q = ["a"]; const first = q[0]; });
test("unresolved", () => { ` + checks + `verifyElsewhere(p); });
`})
	shown := map[string]bool{}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T701" {
				shown[g.Test] = true
			}
		}
	}
	lines := map[string]int{}
	for _, d := range report.Diagnostics {
		lines[d.Test] = d.Declaration.Line
	}
	for _, tc := range []struct {
		test            string
		shown, withheld bool
	}{
		{"only types", true, false},
		{"item read", false, true},
		{"other item read", true, false},
		{"unresolved", false, false},
	} {
		if lines[tc.test] == 0 {
			t.Fatalf("%s was not discovered", tc.test)
		}
		if shown[tc.test] != tc.shown {
			t.Errorf("%s: T701 shown = %v, want %v", tc.test, shown[tc.test], tc.shown)
		}
		prefix := fmt.Sprintf("%s:%d: T701 withheld: ", path, lines[tc.test])
		warned := slices.ContainsFunc(report.Run.Warnings, func(w string) bool { return strings.HasPrefix(w, prefix) })
		if warned != tc.withheld {
			t.Errorf("%s: withheld warning = %v, want %v; warnings %q", tc.test, warned, tc.withheld, report.Run.Warnings)
		}
	}
}
