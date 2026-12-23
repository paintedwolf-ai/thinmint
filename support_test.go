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
func supportOf(t *testing.T, unsupported, language, file, match, clear string) *engine.ExampleTestReport {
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
		src += fmt.Sprintf("  - {name: %s, surface: %s, expect: %s, files: {%s: %q}}\n", ex.expect, language, ex.expect, file, ex.body)
	}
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

func TestSupportComesFromExamples(t *testing.T) {
	const reason = "  unsupported: {py: no such thing in Python}\n"
	for _, tc := range []struct {
		name, unsupported, match, clear string
		supported                       bool
		failures                        string
	}{
		{"both examples hold", "", ofText, ofNumbers, true, ""},
		{"the match is clear", "", ofNumbers, ofNumbers, false, "clear missing_surface"},
		{"the match is unknown", "", undecidable, ofNumbers, false, "unknown missing_surface"},
		{"the control is unknown", "", ofText, undecidable, false, "unknown missing_surface"},
		{"the match is unknown, with a reason", reason, undecidable, ofNumbers, false, ""},
		{"the control is unknown, with a reason", reason, ofText, undecidable, false, ""},
		{"a reason excuses no false finding", reason, ofText, ofText, false, "match"},
		{"a reason that no longer holds", reason, ofText, ofNumbers, true, "supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := supportOf(t, tc.unsupported, "py", "test_a.py", tc.match, tc.clear)
			var got []string
			for _, f := range rep.Failures {
				got = append(got, f.Got)
			}
			if s := strings.Join(got, " "); s != tc.failures {
				t.Errorf("failures %q, want %q: %+v", s, tc.failures, rep.Failures)
			}
			if supported := len(rep.Coverage[0].Supported) == 1; supported != tc.supported {
				t.Errorf("supported is %v, want %v: %+v", supported, tc.supported, rep.Coverage[0])
			}
		})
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
