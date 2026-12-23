package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// The rule compares every three checks of a test, so 25 checks take more steps
// than one rule has for one test, and 2 checks do not.
const cubicRule = `schema: thinmint.rules/v1
rules:
  - id: CUBIC
    title: Three checks share an operand
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: a
      where:
        exists:
          from: test.checks
          as: b
          where:
            exists:
              from: test.checks
              as: c
              where:
                all:
                  - fact: [same, a.subject, c.expected]
                  - fact: [same, b.subject, c.expected]
    witness: source_span
    risk: Probe.
    advice: Probe.
`

// Every format says which tests a limit cut, and that a gate which passed did
// not see them in full. A scan without a cut says nothing of it.
func TestCutsAreReportedInEveryFormat(t *testing.T) {
	many := "from prod import f\n\n\ndef test_a():\n" + strings.Repeat("    assert f() == 1\n", 25) +
		"\n\ndef test_b():\n" + strings.Repeat("    assert f() == 1\n", 25) +
		"\n\ndef test_c():\n    assert f() == 1\n"
	few := "from prod import f\n\n\ndef test_a():\n" + strings.Repeat("    assert f() == 1\n", 2)
	for _, tc := range []struct {
		name, source string
		cut          bool
	}{{"two tests cut", many, true}, {"none cut", few, false}} {
		t.Run(tc.name, func(t *testing.T) {
			scanRevisions(t, map[string]string{"README": "fixture\n"}, map[string]string{
				"prod.py":      "def f():\n    return 1\n",
				"test_many.py": tc.source,
				"cubic.yaml":   cubicRule,
			})
			scan := func(format string) string {
				t.Helper()
				out, err := captureStdout(t, func() error {
					return run([]string{"scan", "--rules-file", "cubic.yaml", "--gate", "--format", format, "."})
				})
				if err != nil {
					t.Fatalf("%s: a cut must not change the exit code: %v", format, err)
				}
				return out
			}
			says := func(format, out, line string) {
				t.Helper()
				if strings.Contains(out, line) != tc.cut {
					t.Errorf("%s: %q in the output, want %v:\n%s", format, line, tc.cut, out)
				}
			}
			const line = "Not evaluated in full: 2 tests (tuple budget exhausted), first at test_many.py:4"
			says("text", scan("text"), line+".\n")
			markdown := scan("markdown")
			says("markdown", markdown, "- "+line+"\n")
			says("markdown", markdown, "Gate: **passed**; 2 tests were not evaluated in full\n")
			if strings.Contains(markdown, "Gate: **passed**\n") == tc.cut {
				t.Errorf("markdown: a gate that passed alone, want %v:\n%s", !tc.cut, markdown)
			}
			says("sarif", scan("sarif"), "test_many.py:4: CUBIC: tuple budget exhausted")
			var report engine.Report
			if err := json.Unmarshal([]byte(scan("json")), &report); err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.cut {
				want = 2
			}
			if got := report.Run.Unknowns.Open["CUBIC: tuple budget"]; got != want || report.Run.Truncated != want {
				t.Errorf("json: %d answers wait for the budget and %d cuts, want %d of each", got, report.Run.Truncated, want)
			}
		})
	}
}
