package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// replayCase names one test of an inert fixture. Shown lists the value T703
// may offer. Withheld expects a warning that names the blocking operation.
type replayCase struct {
	path, test string
	shown      []string
	pairKind   string
	withheld   bool
}

func webReplayFixture(ext string) (map[string]string, []replayCase) {
	path := "web_" + ext + "/shape.test." + ext
	return map[string]string{
			"web_" + ext + "/prod." + ext: "export function compute(x) { return \"ok\"; }\nexport function count(x) { return 3; }\nexport function wide(x) { return 3n; }\n",
			path: `import { compute, count, wide } from "./prod";
test("wrapper class", () => { const r = compute(1); expect(r).toBeInstanceOf(String); });
test("text type", () => { const r = compute(1); expect(typeof r).toBe("string"); });
test("indexed text", () => { const r = compute(1); expect(typeof r).toBe("string"); r[0].length; });
test("other text", () => { const r = compute(1); expect(typeof r).toBe("string"); const s = "ok"; s[0].length; });
test("aliased tag", () => { const n = count(1); const tag = typeof n; expect(tag).toBe("number"); });
test("overwritten tag", () => { const n = count(1); let tag = typeof n; tag = "number"; expect(tag).toBe("number"); });
test("wide integer", () => { const n = wide(1); expect(typeof n).toBe("number"); });
test("wide integer negative", () => { const n = wide(1); expect(typeof n).not.toBe("string"); });
test("number type", () => { const n = count(1); expect(typeof n).toBe("number"); });
test("unresolved", () => { const n = count(1); expect(typeof n).toBe("number"); verifyElsewhere(n); });
`}, []replayCase{
			{path: path, test: "wrapper class"},
			{path: path, test: "text type", shown: []string{""}},
			{path: path, test: "indexed text", withheld: true},
			{path: path, test: "other text", shown: []string{""}},
			{path: path, test: "aliased tag", shown: []string{"0"}},
			{path: path, test: "overwritten tag"},
			{path: path, test: "wide integer"},
			{path: path, test: "wide integer negative"},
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
		"py/prod.py": "def compute(x):\n    return \"ok\"\n\ndef ratio(x):\n    return x / 2\n\ndef flag(x):\n    return x == 1\n\ndef opaque(x):\n    return unknown(x)\n\ndef take(x, f):\n    f(x)\n    return \"ok\"\n",
		"py/test_shape.py": `from prod import compute, ratio, flag, opaque, take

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
    r = compute(1)
    assert isinstance(r, str)
    seed = derive_elsewhere(lambda: r)

def test_producer_unknown():
    r = opaque(1)
    assert isinstance(r, int)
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
	const py, goTest = "py/test_shape.py", "goshape/shape_test.go"
	cases := []replayCase{
		{path: py, test: "test_float", pairKind: "float"},
		{path: py, test: "test_float_present", pairKind: "float"},
		{path: py, test: "test_int", pairKind: "number"},
		{path: py, test: "test_int_not_float", pairKind: "number"},
		{path: py, test: "test_int_and_float"},
		{path: py, test: "test_bool_not_int"},
		{path: py, test: "test_bool_not_float", pairKind: "bool"},
		{path: py, test: "test_subscript", withheld: true},
		{path: py, test: "test_subscript_other", shown: []string{""}},
		{path: py, test: "test_helper", shown: []string{""}},
		{path: py, test: "test_helper_subscript", withheld: true},
		{path: py, test: "test_unresolved"},
		{path: py, test: "test_unresolved_other", pairKind: "float"},
		{path: py, test: "test_unpack", withheld: true},
		{path: py, test: "test_bitwise_float", withheld: true},
		{path: py, test: "test_bitwise_text", withheld: true},
		{path: py, test: "test_bitwise_other", pairKind: "float"},
		{path: py, test: "test_closure_argument", shown: []string{""}},
		{path: py, test: "test_callback", withheld: true},
		{path: py, test: "test_callback_once"},
		{path: py, test: "test_callback_reused"},
		{path: py, test: "test_unresolved_input"},
		{path: py, test: "test_unresolved_receiver"},
		{path: py, test: "test_producer_unknown"},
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
	t.Parallel()
	files, cases := replayFixtures()
	report := lossScan(t, nil, files)
	shown := map[string][]string{}
	pairs := map[string]string{}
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
			if f.Witness.Type == "observation_pair" {
				var pair []struct{ Type, Value string }
				if err := json.Unmarshal([]byte(f.Witness.ValidatedValue), &pair); err != nil || len(pair) != 2 || pair[0].Type != pair[1].Type || pair[0].Value == pair[1].Value {
					t.Fatalf("invalid admitted pair %+v", f.Witness)
				}
				kind := pair[0].Type
				for _, item := range pair {
					var err error
					switch kind {
					case "float":
						var n float64
						n, err = strconv.ParseFloat(item.Value, 64)
						if n == float64(int64(n)) {
							t.Fatalf("integer for float-only check: %+v", item)
						}
					case "number":
						_, err = strconv.ParseInt(item.Value, 10, 64)
					case "bool":
						_, err = strconv.ParseBool(item.Value)
					default:
						t.Fatalf("unexpected pair %+v", pair)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				variant := "no_witness"
				if g.Incomplete {
					variant = ""
				}
				if _, single := f.Witness.Example(); single || f.AdviceVariant != variant || f.RecommendedCheck != "" {
					t.Fatalf("pair used as a single rejection target: %+v", f)
				}
				pairs[key] = kind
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
	requireAnalyzedSurfaces(t, report.Run.Languages, "js", "ts", "tsx")
	for _, tc := range cases {
		t.Run(tc.path+"/"+tc.test, func(t *testing.T) {
			t.Parallel()
			key := tc.path + "\x00" + tc.test
			d, ok := tests[key]
			if !ok {
				t.Fatal("declaration was not discovered")
			}
			if pairs[key] != tc.pairKind {
				t.Fatalf("paired kind %q, want %q", pairs[key], tc.pairKind)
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

func TestDistinctShapeEvidence(t *testing.T) {
	t.Parallel()
	report := lossScan(t, nil, map[string]string{
		"prod.py": `def label():
    return "aa"
def blank():
    return ""
def nothing():
    return []
def mixed():
    return [1,"b"]
`,
		"test_shape.py": `from prod import label, blank, nothing, mixed
def test_same_length():
    assert len(label()) == 2
def test_no_text():
    assert len(blank()) == 0
def test_no_items():
    assert len(nothing()) == 0
def test_any_size():
    assert isinstance(nothing(), list)
def test_unknown_items():
    assert len(mixed()) == 2
def test_checked():
    value = label()
    assert len(value) == 2
    assert value == "aa"
`,
	})
	if report.Run.Tests != 6 {
		t.Fatalf("read %d tests", report.Run.Tests)
	}
	seen := map[string]bool{}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T703" {
				continue
			}
			w := f.Witness
			if w == nil || !w.Validated {
				t.Fatalf("unvalidated shape finding in %s", g.Test)
			}
			switch g.Test {
			case "test_same_length":
				if w.Type != "observation_trace" || w.ValidatedValue == "aa" || len(w.ValidatedValue) != 2 {
					t.Fatalf("wrong replacement: %+v", w)
				}
			case "test_any_size":
				var pair []struct{ Type, Value string }
				if w.Type != "observation_pair" || json.Unmarshal([]byte(w.ValidatedValue), &pair) != nil || len(pair) != 2 || pair[0].Type != "length" || pair[1].Type != "length" || pair[0].Value == pair[1].Value {
					t.Fatalf("expected two distinct lengths, got %+v", w)
				}
				for _, item := range pair {
					n, err := strconv.Atoi(item.Value)
					if err != nil || n < 0 {
						t.Fatalf("bad length %+v", item)
					}
				}
			default:
				t.Errorf("unjustified claim in %s: %+v", g.Test, w)
			}
			seen[g.Test] = true
		}
	}
	if !seen["test_same_length"] || !seen["test_any_size"] {
		t.Errorf("missing witnesses, got %v", seen)
	}
}

func TestObservationLengthRequiresVariableResult(t *testing.T) {
	t.Parallel()
	report := lossScan(t, nil, map[string]string{
		"prod.go": `package p
type Fixed [2]int
func blank() [2]int { return [2]int{} }
func values() [2]int { return [2]int{3, 4} }
func named() Fixed { return Fixed{3, 4} }
func items() []int { return []int{3, 4} }
func both() ([]int, [2]int) { return []int{3, 4}, [2]int{} }
`,
		"items_test.go": `package p
import "testing"
func TestBlank(t *testing.T) { if len(blank()) <= 0 { t.Fatal() } }
func TestFixed(t *testing.T) { if len(values()) <= 0 { t.Fatal() } }
func TestNamed(t *testing.T) { if len(named()) <= 0 { t.Fatal() } }
func TestSlice(t *testing.T) { if len(items()) <= 0 { t.Fatal() } }
func TestSecond(t *testing.T) { _, v := both(); if len(v) <= 0 { t.Fatal() } }
func TestFirst(t *testing.T) { v, _ := both(); if len(v) <= 0 { t.Fatal() } }
`,
	})
	want := map[string]bool{"TestSlice": true, "TestFirst": true}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T703" {
				continue
			}
			var items []int
			w := f.Witness
			if !want[g.Test] || w == nil || !w.Validated || json.Unmarshal([]byte(w.ValidatedValue), &items) != nil || len(items) == 0 || slices.Equal(items, []int{3, 4}) {
				t.Errorf("%s: invalid replacement %+v", g.Test, w)
			}
			delete(want, g.Test)
		}
	}
	if report.Run.Tests != 6 || len(want) != 0 {
		t.Errorf("read %d tests, missing slice alternatives %v", report.Run.Tests, want)
	}
}

func TestSharedSubtestReplayRespectsCombinedConstraints(t *testing.T) {
	t.Parallel()
	const prodGo = `package sample
func produce() string { return "foo" }
func produceUnknown(x bool) string { if x { return "foo" }; return "bar" }
func sideEffect(s string) { println(s) }
`
	t.Run("unconditional child length constrains known parent and child alternatives to length 3", func(t *testing.T) {
		t.Parallel()
		rep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	t.Run("len", func(t *testing.T) {
		if len(s) != 3 { t.Fatal("bad len") }
	})
}
`,
		})
		seen := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID != "T703" {
					continue
				}
				w := f.Witness
				if w == nil || !w.Validated || w.Type != "observation_trace" || len(w.ValidatedValue) != 3 || w.ValidatedValue == "foo" {
					t.Fatalf("%s: expected validated 3-char alternative distinct from \"foo\", got %+v", g.Test, w)
				}
				if !strings.Contains(f.Recommendation, w.ValidatedValue) {
					t.Fatalf("%s: recommendation %q does not reference validated alternative %q", g.Test, f.Recommendation, w.ValidatedValue)
				}
				seen[g.Test] = true
			}
		}
		if !seen["TestParent"] || !seen["TestParent/len"] {
			t.Fatalf("expected satisfiable T703 recommendations on both parent and child, got %v", seen)
		}
	})

	t.Run("unconditional child length constrains both members of unknown observation pair to length 3", func(t *testing.T) {
		t.Parallel()
		rep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produceUnknown(testing.Short())
	if len(s) == 0 { t.Fatal("empty") }
	t.Run("len", func(t *testing.T) {
		if len(s) != 3 { t.Fatal("bad len") }
	})
}
`,
		})
		seen := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID != "T703" {
					continue
				}
				w := f.Witness
				var pair []struct{ Type, Value string }
				if w == nil || !w.Validated || w.Type != "observation_pair" || json.Unmarshal([]byte(w.ValidatedValue), &pair) != nil || len(pair) != 2 {
					t.Fatalf("%s: expected validated observation_pair, got %+v", g.Test, w)
				}
				if len(pair[0].Value) != 3 || len(pair[1].Value) != 3 || pair[0].Value == pair[1].Value {
					t.Fatalf("%s: both pair members must be distinct 3-char strings, got %+v", g.Test, pair)
				}
				seen[g.Test] = true
			}
		}
		if !seen["TestParent"] || !seen["TestParent/len"] {
			t.Fatalf("expected observation_pair on both parent and child, got %v", seen)
		}
	})

	t.Run("unconditional child exact value check leaves no contradicting T703 on parent or child", func(t *testing.T) {
		t.Parallel()
		rep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	t.Run("exact", func(t *testing.T) {
		if s != "foo" { t.Fatal("wrong") }
	})
}
`,
		})
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" {
					t.Fatalf("%s: unexpected T703 when unconditional child checks exact value: %+v", g.Test, f.Witness)
				}
			}
		}
	})

	t.Run("impure use in unconditional child withholds replay on shared value", func(t *testing.T) {
		t.Parallel()
		rep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	t.Run("impure", func(t *testing.T) {
		sideEffect(s)
	})
}
`,
		})
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" {
					t.Fatalf("%s: unexpected T703 despite impure child use: %+v", g.Test, f.Witness)
				}
			}
		}
	})

	t.Run("conditional uninvoked and distinct-value controls remain isolated", func(t *testing.T) {
		t.Parallel()
		condRep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	if testing.Short() {
		t.Run("len", func(t *testing.T) {
			if len(s) != 3 { t.Fatal("bad len") }
		})
	}
}
`,
		})
		for _, g := range condRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" {
					t.Fatalf("conditional control: unexpected T703 on %s: %+v", g.Test, f.Witness)
				}
			}
		}

		uninvokedRep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	_ = func(t *testing.T) {
		if len(s) != 3 { t.Fatal("bad len") }
	}
}
`,
		})
		sawT409 := false
		for _, g := range uninvokedRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T409" {
					sawT409 = true
				}
			}
		}
		if !sawT409 {
			t.Fatalf("uninvoked control: expected T409 on uninvoked closure")
		}

		distinctRep := lossScan(t, nil, map[string]string{
			"prod.go": prodGo,
			"sample_test.go": `package sample
import "testing"
func TestParent(t *testing.T) {
	s := produce()
	if len(s) == 0 { t.Fatal("empty") }
	t.Run("other", func(t *testing.T) {
		other := produce()
		if len(other) != 3 { t.Fatal("bad len") }
	})
}
`,
		})
		got := map[string]string{}
		for _, g := range distinctRep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" && f.Witness != nil && f.Witness.Validated {
					got[g.Test] = f.Witness.ValidatedValue
				}
			}
		}
		if len(got["TestParent"]) != 1 || len(got["TestParent/other"]) != 3 {
			t.Fatalf("distinct-value control: expected 1-char on TestParent and 3-char on TestParent/other, got %v", got)
		}
	})
}
