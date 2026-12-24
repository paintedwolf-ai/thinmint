package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A closure defined before a result can read it when a later check calls it.
// Replaying the input is settled only when no such reader remains.
func TestInputReplayAccountsForEarlierClosures(t *testing.T) {
	plan, err := query.Compile([]query.Source{{Name: "replay.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XReplay
  title: Input replay probe
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [check_operator, item, contains]
      - fact: [consistent, test, item.subject, item.expected]
  witness: typed_value
  risk: Probe only.
  advice: Probe only.
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	py := func(body string) map[string]string {
		return map[string]string{"test_case.py": "def test_case():\n" + body}
	}
	ts := func(body string) map[string]string {
		return map[string]string{"case.test.ts": "test('case', () => {\n" + body + "});\n"}
	}
	cases := []struct {
		name  string
		files map[string]string
		want  query.Truth
	}{
		{"py no other reader", py(`    out = emit("alpha")
    assert "alpha" in out
    assert parse(2) == 4
`), query.True},
		{"py uncalled nested function", py(`    def unrelated():
        return 1
    out = emit("alpha")
    assert "alpha" in out
    assert parse(2) == 4
`), query.True},
		{"py direct check rejects the input", py(`    out = emit("alpha")
    assert "alpha" in out
    assert out == "alpha!"
`), query.False},
		{"py nested function reads the result", py(`    def read_out():
        return out
    out = emit("alpha")
    assert "alpha" in out
    assert read_out() == "alpha!"
`), query.False},
		{"ts no other reader", ts(`  const out = emit("alpha");
  expect(out).toContain("alpha");
  expect(parse(2)).toBe(4);
`), query.True},
		{"ts direct check rejects the input", ts(`  const out = emit("alpha");
  expect(out).toContain("alpha");
  expect(out).toBe("alpha!");
`), query.False},
		{"ts arrow function reads the result", ts(`  let out = "";
  const read = () => out;
  out = emit("alpha");
  expect(out).toContain("alpha");
  expect(read()).toBe("alpha!");
`), query.Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scanRevisions(t, tc.files, tc.files)
			o := engine.Options{Severity: "low", Workers: 1}
			rep, err := engine.Scan(plan, o)
			if err != nil {
				t.Fatal(err)
			}
			if _, isTS := tc.files["case.test.ts"]; isTS {
				if rep.Run.Tests != 0 || hasRule(rep, "XReplay") {
					t.Errorf("expected 0 tests and 0 findings for TypeScript, got tests=%d groups=%d", rep.Run.Tests, len(rep.Groups))
				}
				requireUnsupportedSurfaces(t, rep.Run.Unsupported, "ts")
				return
			}
			requireUnsupportedSurfaces(t, rep.Run.Unsupported)
			if got := hasRule(rep, "XReplay"); got != (tc.want == query.True) {
				t.Errorf("finding reported = %v for a replay that should be %s", got, tc.want)
			}
			target := "test_case.py::test_case"
			if _, ok := tc.files["case.test.ts"]; ok {
				target = "case.test.ts::case"
			}
			exp, err := engine.ExplainRule(plan, o, "XReplay", target)
			if err != nil {
				t.Fatal(err)
			}
			var got []query.Truth
			for _, b := range exp.Bindings {
				got = append(got, b.Truth)
			}
			if !slices.Contains(got, tc.want) {
				t.Errorf("binding truths = %v, want one %s", got, tc.want)
			}
		})
	}
}

// The output is "100red". Both "" and "red" can satisfy an assertion
// while making a different read in the test fail.
func TestScalarReplayChecksOtherReads(t *testing.T) {
	report := scanAllRules(t, map[string]string{
		"text.go": `package sample
func tag(s string) string { return "100" + s }
`,
		"text_test.go": `package sample
import ("strings"; "testing")
func TestRead(t *testing.T) {
	s := tag("red")
	_ = s[3]
	if !strings.Contains(s, "red") { t.Fatal() }
}
func TestSafe(t *testing.T) {
	s := tag("red")
	_ = s[2]
	if !strings.Contains(s, "red") { t.Fatal() }
}
func TestDivision(t *testing.T) {
	s := tag("red")
	if !strings.Contains(s, "red") { t.Fatal() }
	_ = 1 / (s[2] - 100)
}
func TestAlias(t *testing.T) {
	s := tag("red")
	copy := s
	_ = copy[0]
	if strings.Contains(s, "bad") { t.Fatal() }
}
func TestSeparate(t *testing.T) {
	s := tag("red")
	_ = tag("blue")[0]
	if strings.Contains(s, "bad") { t.Fatal() }
}
`,
		"prod.py": `def tag(s: str) -> str:
    return str("100" + s)
`,
		"test_text.py": `from prod import tag

def test_alias():
    s = tag("red")
    copy = s
    assert "red" in s
    copy[0x3]

def test_safe():
    s = tag("red")
    s[2]
    assert "red" in s and "r" in s and "e" in s

def test_whole_float():
    s = tag("red")
    s[1.0]
    assert "red" in s

def test_multibyte():
    s = tag("é")
    s[1]
    assert "é" in s

def test_unpacked():
    s = tag("red")
    a, b, c, d, e, f = s
    assert "red" in s

def test_shared_condition():
    s = tag("red")
    both = "red" in s and "r" in s
    assert both
    s[3 if both else 0]

def test_separate():
    s = tag("red")
    assert tag("blue") == "100blue"
    assert "red" in s

def test_empty():
    s = tag("red")
    s[0]
    assert "bad" not in s

def test_other():
    s = tag("red")
    tag("blue")[0]
    assert "bad" not in s
`,
	})
	if report.Run.Truncated != 0 {
		t.Fatalf("truncated scan: %d", report.Run.Truncated)
	}
	for _, tc := range []struct {
		test, rule, value string
		valid             bool
	}{
		{"TestRead", "T307", "", false},
		{"TestSafe", "T307", "red", true},
		{"TestDivision", "T307", "", false},
		{"TestAlias", "T306", "", false},
		{"TestSeparate", "T306", "", true},
		{"test_alias", "T307", "", false},
		{"test_safe", "T307", "red", true},
		{"test_whole_float", "T307", "", false},
		{"test_multibyte", "T307", "", false},
		{"test_unpacked", "T307", "", false},
		{"test_shared_condition", "T307", "", false},
		{"test_separate", "T307", "red", true},
		{"test_empty", "T306", "", false},
		{"test_other", "T306", "", true},
	} {
		if d := requireDiagnostic(t, report, tc.test); d.Skipped || d.Checks == 0 {
			t.Errorf("%s: missing active assertion", tc.test)
		}
		found := false
		for _, f := range findingsForTest(report, tc.test) {
			if f.Rule.ID == tc.rule {
				found = true
				if w := f.Witness; w == nil || !w.Validated || w.Type != "text" || w.Value != tc.value {
					t.Errorf("%s: unexpected witness %+v", tc.test, w)
				}
			}
		}
		if found != tc.valid {
			t.Errorf("%s: %s found=%v", tc.test, tc.rule, found)
		}
	}
}

// The owner hands a guard to unknown code. A later call using the guard may
// reject an empty replacement, but only if the result reaches that call.
func TestReplayThroughRegisteredCallback(t *testing.T) {
	report := scanAllRules(t, map[string]string{
		"filter.go": `package sample
import "example.org/registry"
type filter struct { check func(string) }
func register(check func(string)) filter {
	registry.Save(check)
	return filter{check}
}
func apply(f filter, s string) { f.check(s) }
func render(s string) string { return s + "!" }
`,
		"filter_test.go": `package sample
import ("strings"; "testing")
func TestRender(t *testing.T) {
	f := register(func(s string) { if s == "" { panic("empty") } })
	t.Run("checked", func(t *testing.T) {
		out := render("a")
		apply(f, out)
		if strings.Contains(out, "bad") { t.Fatal() }
	})
	t.Run("unrelated", func(t *testing.T) {
		out := render("a")
		apply(f, "ok")
		if strings.Contains(out, "bad") { t.Fatal() }
	})
}
`,
	})
	if report.Run.Truncated != 0 {
		t.Fatalf("truncated scan: %d", report.Run.Truncated)
	}
	for _, name := range []string{"TestRender/checked", "TestRender/unrelated"} {
		if d := requireDiagnostic(t, report, name); d.Skipped || d.Checks == 0 {
			t.Fatalf("missing exclusion in %s", name)
		}
		found := false
		for _, f := range findingsForTest(report, name) {
			if f.Rule.ID != "T306" {
				continue
			}
			found = true
			if w := f.Witness; w == nil || !w.Validated || w.Type != "text" || w.Value != "" {
				t.Errorf("%s: unexpected witness %+v", name, w)
			}
		}
		if found != (name == "TestRender/unrelated") {
			t.Errorf("%s: empty output admitted=%v", name, found)
		}
	}
}
