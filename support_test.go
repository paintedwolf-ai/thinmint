package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const (
	alwaysTrue  = "def test_a():\n    assert 1 == 1\n"
	compared    = "from prod import f\ndef test_a():\n    assert f() == 1\n"
	undecidable = "def test_a():\n    assert ready() and other()\n"
)

// supportOf runs one rule that finds a check of two literals.
func supportOf(t *testing.T, unsupported, language, match, clear string) *engine.ExampleTestReport {
	t.Helper()
	src := `schema: thinmint.rules/v1
rules:
- id: Literals
  title: Both sides are literals
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      all:
      - fact: [check_operator, c, equal]
      - fact: [literal, c.subject]
      - fact: [literal, c.expected]
  witness: source_span
  risk: Risk.
  advice: Advice.
` + unsupported + "  examples:\n"
	for _, ex := range []struct{ expect, body string }{{"match", match}, {"clear", clear}} {
		src += fmt.Sprintf("  - {name: %s, surface: %s, expect: %s, files: {test_a.py: %q, prod.py: %q}}\n", ex.expect, language, ex.expect, ex.body, "def f():\n    return 1\n")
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
		{"both examples hold", "", alwaysTrue, compared, true, ""},
		{"the match is clear", "", compared, compared, false, "clear missing_surface"},
		{"the match is unknown", "", undecidable, compared, false, "unknown missing_surface"},
		{"the control is unknown", "", alwaysTrue, undecidable, false, "unknown missing_surface"},
		{"the match is unknown, with a reason", reason, undecidable, compared, false, ""},
		{"the control is unknown, with a reason", reason, alwaysTrue, undecidable, false, ""},
		{"a reason excuses no false finding", reason, alwaysTrue, alwaysTrue, false, "match"},
		{"a reason that no longer holds", reason, alwaysTrue, compared, true, "supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := supportOf(t, tc.unsupported, "py", tc.match, tc.clear)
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

func TestUnsupportedLanguageIsNotMeasured(t *testing.T) {
	rep := supportOf(t, "", "rb", alwaysTrue, compared)
	if rep.Unmeasured != 2 || rep.Total != 0 || len(rep.Failures) != 0 || len(rep.Coverage[0].Supported) != 0 {
		t.Errorf("examples in a language that is not supported yet were counted: %+v", rep)
	}
}
