package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const (
	ofText      = "def test_a():\n    assert \"a\" == \"a\"\n"
	ofNumbers   = "def test_a():\n    assert 1 == 1\n"
	undecidable = "from vendorlib import f\ndef test_a():\n    assert f() == \"a\"\n"
)

// supportOf runs one rule that finds a comparison of a text.
func supportOf(t *testing.T, unsupported, language, file, match, clear string, more ...string) *engine.ExampleTestReport {
	t.Helper()
	src := `schema: thinmint.rules/v1
rules:
- id: Texts
  title: The subject is a text
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      all:
      - fact: [check_operator, c, equal]
      - fact: [text, c.subject]
  witness: source_span
  risk: Risk.
  advice: Advice.
` + unsupported + "  examples:\n"
	for _, ex := range []struct{ expect, body string }{{"match", match}, {"clear", clear}} {
		if ex.body != "" {
			src += fmt.Sprintf("  - {name: %s, surface: %s, expect: %s, files: {%s: %q}}\n", ex.expect, language, ex.expect, file, ex.body)
		}
	}
	src += strings.Join(more, "")
	plan, err := query.Compile([]query.Source{{Name: "r.yaml", Data: []byte(src)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{RequireExamples: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// waits is an example that says what it waits for.
func waits(name, expect, body string) string {
	return fmt.Sprintf("  - {name: %s, surface: py, expect: %s, waits: Lengths., files: {test_a.py: %q}}\n", name, expect, body)
}

func TestSupportComesFromExamples(t *testing.T) {
	const reason = "  unsupported: {py: no such thing in Python}\n"
	for _, tc := range []struct {
		name, unsupported, match, clear, more string
		says                                  string
		passed                                int
		failures                              string
	}{
		{"both examples hold", "", ofText, ofNumbers, "", "yes", 2, ""},
		{"the match is clear", "", ofNumbers, ofNumbers, "", "", 1, "clear missing_surface"},
		{"the match is unknown", "", undecidable, ofNumbers, "", "", 1, "unknown missing_surface"},
		{"the control is unknown", "", ofText, undecidable, "", "", 1, "unknown missing_surface"},
		{"another match waits", "", ofText, ofNumbers, waits("more", "match", undecidable), "yes, but Lengths.", 2, ""},
		{"another control waits", "", ofText, ofNumbers, waits("more", "clear", undecidable), "yes, but Lengths.", 2, ""},
		{"the only match waits", "", "", ofNumbers, waits("more", "match", undecidable), "no, Lengths.", 1, ""},
		{"the only control waits", "", ofText, "", waits("more", "clear", undecidable), "no, Lengths.", 1, ""},
		{"what waits is certainly clear", "", ofText, ofNumbers, waits("more", "match", ofNumbers), "", 2, "clear missing_surface"},
		{"what waits is a false finding", "", ofText, ofNumbers, waits("more", "clear", ofText), "", 2, "match missing_surface"},
		{"what waits holds", "", ofText, ofNumbers, waits("more", "match", ofText), "", 2, "holds missing_surface"},
		{"no match, with a reason", reason, "", ofNumbers, "", "no, no such thing in Python", 1, "missing_positive"},
		{"a match, with a reason", reason, ofText, ofNumbers, "", "yes", 2, "has_match"},
		{"a match that waits, with a reason", reason, ofText, ofNumbers, waits("more", "match", undecidable), "yes, but Lengths.", 2, "has_match"},
		{"a reason excuses nothing", reason, undecidable, ofNumbers, "", "", 1, "unknown has_match missing_surface"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := supportOf(t, tc.unsupported, "py", "test_a.py", tc.match, tc.clear, tc.more)
			var got []string
			for _, f := range rep.Failures {
				got = append(got, f.Got)
			}
			if s := strings.Join(got, " "); s != tc.failures {
				t.Errorf("failures %q, want %q: %+v", s, tc.failures, rep.Failures)
			}
			says, c := "", rep.Coverage[0]
			switch {
			case len(c.Supported) == 1 && len(c.Gaps["py"]) > 0:
				says = "yes, but " + strings.Join(c.Gaps["py"], " ")
			case len(c.Supported) == 1:
				says = "yes"
			case c.Unsupported["py"] != "":
				says = "no, " + c.Unsupported["py"]
			}
			if says != tc.says || rep.Passed != tc.passed {
				t.Errorf("says %q with %d passed, want %q with %d: %+v", says, rep.Passed, tc.says, tc.passed, c)
			}
		})
	}
}

func TestWaitsNeedsAReasonAndAnAnswer(t *testing.T) {
	const rule = "schema: thinmint.rules/v1\nrules:\n- {id: A, title: T, scope: test, severity: low, claim: cannot_fail, select: {from: test.checks, as: c, where: {fact: [check_operator, c, equal]}}, witness: source_span, risk: R., advice: A., examples: [{name: a, surface: py, files: {test_a.py: x}, %s}]}\n"
	for tail, ok := range map[string]bool{
		"expect: match, waits: Lengths.":   true,
		"expect: clear, waits: Lengths.":   true,
		"expect: match, waits: ' '":        false,
		"expect: unknown, waits: Lengths.": false,
	} {
		_, err := query.Compile([]query.Source{{Name: "r.yaml", Data: fmt.Appendf(nil, rule, tail)}}, engine.Registry())
		if (err == nil) != ok {
			t.Errorf("%s: %v", tail, err)
		}
	}
}

func TestExamplesWaitForTheirLanguage(t *testing.T) {
	const ruby = "require 'minitest/autorun'\nclass TestA < Minitest::Test\n  def test_a\n    assert_equal 'a', 'a'\n  end\nend\n"
	for _, tc := range []struct {
		name, file, body string
		failures         int
	}{
		{"a test in a language that waits", "test_a.rb", ruby, 0},
		{"a test in a language that is supported", "test_a.py", ofText, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := supportOf(t, "", "rb", tc.file, tc.body, tc.body)
			if rep.Waiting["rb"] != 2 || rep.Total != 0 || rep.Passed != 0 || len(rep.Failures) != tc.failures || len(rep.Coverage[0].Supported) != 0 {
				t.Errorf("want 2 waiting examples and %d failures: %+v", tc.failures, rep)
			}
		})
	}
}
