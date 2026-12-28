package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

func TestCommandOptions(t *testing.T) {
	bin := buildThinmintBinary(t)
	const target = "test_choice.py::test_choice"
	dir := initGitFixture(t, map[string]string{"test_choice.py": "def test_choice():\n    assert True\n"})
	for _, args := range [][]string{
		{"scan", "--diff=false"},
		{"scan", "--entity", "Check"},
		{"languages", "--gate"},
		{"frameworks", "--format", "text"},
		{"rules", "--format", "json", "schema"},
		{"rules", "--by", "question", "test"},
		{"rules", "test", "--by", "entity"},
		{"predicates", "--limit", "1"},
		{"facts", "--format", "markdown", target},
		{"facts", "--workers", "-1", target},
		{"facts", "--entity=", target},
		{"facts", "--fact=", target},
		{"facts", "--entity", "Checkers", target},
		{"facts", "--entity", "Exit", target},
		{"facts", "--fact", "check_kinds", target},
		{"facts", "--fact", "exit_kind", target},
		{"facts", "--entity", "Loop", "--fact", "check_kind", target},
		{"facts", "--diff", "--entity", "Checkers", target, target},
		{"explain", "--rule", "T405", "--workers", "7", target},
		{"explain", "--rule", "T405", "--format", "sarif", target},
		{"explain", "--rule", "T405", "--gate", target},
		{"explain", "--rule", "T405", target, target},
	} {
		if code, out, err := runBinary(t, bin, dir, args...); code != 2 || out != "" || err == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, err)
		}
	}
	for _, tc := range []struct {
		kind, name string
		count      int
	}{
		{"cHeCk", "check_kind", 1},
		{"Loop", "item_iteration", 0},
	} {
		code, out, stderr := runBinary(t, bin, dir, "facts", "--entity", tc.kind, "--fact", tc.name, "--format", "json", target)
		var facts engine.FactReport
		if code != 0 || json.Unmarshal([]byte(out), &facts) != nil || facts.Test != "test_choice" || len(facts.Entities) != tc.count {
			t.Fatalf("facts for %s: exit %d, %s %s", tc.kind, code, out, stderr)
		}
		for _, item := range facts.Entities {
			if !strings.EqualFold(item.Kind, tc.kind) || len(item.Facts) == 0 {
				t.Fatalf("missing facts: %+v", item)
			}
			for _, fact := range item.Facts {
				if fact.Name != tc.name {
					t.Errorf("unexpected fact: %+v", fact)
				}
			}
		}
	}
	for _, args := range [][]string{
		{"rules", "--rule", "T405", "test", "--format", "json"},
		{"rules", "--format", "json", "test", "--rule", "T405"},
	} {
		code, out, stderr := runBinary(t, bin, dir, args...)
		var results engine.ExampleTestReport
		if code != 0 || json.Unmarshal([]byte(out), &results) != nil || results.Passed == 0 || results.Passed != results.Total || len(results.Coverage) != 1 || results.Coverage[0].RuleID != "T405" {
			t.Fatalf("%v: exit %d, %s %s", args, code, out, stderr)
		}
	}
}

func TestUsageErrorSafety(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := t.TempDir()
	code, _, stderr := runBinary(t, bin, dir, "unknown")
	if got := cliinterface.ParseTopLevelHelpCommands(stderr); code != 2 || !slices.Equal(got, cliinterface.ExpectedCommands) {
		t.Fatalf("usage: exit %d, commands %v", code, got)
	}
	for _, args := range [][]string{{"scan", "--bad\n\x1b[2J"}, {"rules", "test", "--bad\n\x1b[2J"}, {"facts", "--format", "bad\n\x1b[2J"}} {
		code, _, stderr := runBinary(t, bin, dir, args...)
		if code != 2 || stderr == "" || strings.ContainsAny(strings.TrimSuffix(stderr, "\n"), "\n\x1b") {
			t.Errorf("unsafe diagnostic for %q: exit %d, %q", args, code, stderr)
		}
	}
}

func TestCommandFindingSelection(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"test_choice.py": "def test_choice():\n    assert True\n",
		"test_other.py":  "def test_other():\n    assert True\n",
	})
	code, out, stderr := runBinary(t, bin, dir, "scan", "--format", "json", "test_choice.py")
	if code != 0 {
		t.Fatal(stderr)
	}
	r := decodeGateReport(t, out)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
		t.Fatal(out)
	}
	id := r.Groups[0].Findings[0].ID
	for _, args := range [][]string{{id}, {id, "test_choice.py"}, {id, "test_other.py", "test_choice.py"}} {
		code, out, stderr := runBinary(t, bin, dir, append([]string{"explain", "--format", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
		result := decodeGateReport(t, out)
		if len(result.Groups) != 1 || len(result.Groups[0].Findings) != 1 || result.Groups[0].Findings[0].ID != id {
			t.Fatalf("%v: %s", args, out)
		}
	}
	for _, args := range [][]string{{"explain", id, "test_other.py"}, {"explain", "--rule", r.Groups[0].Findings[0].Rule.ID, id}} {
		if code, out, _ := runBinary(t, bin, dir, args...); code != 2 || out != "" {
			t.Fatalf("%v: exit %d, %s", args, code, out)
		}
	}
}

type failingWriter struct {
	limit   int
	written int
	err     error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.written >= f.limit {
		return 0, f.err
	}
	remain := f.limit - f.written
	if len(p) <= remain {
		f.written += len(p)
		return len(p), nil
	}
	f.written += remain
	return remain, f.err
}

func TestReportRenderersPropagateWriteErrors(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("simulated sink write failure")

	rep := &engine.Report{
		Run: engine.Run{
			Schema: "thinmint/v1",
			Files:  1,
			Tests:  1,
			Checks: 1,
		},
		Groups: []*engine.Group{
			{
				ID:          "grp1",
				Test:        "test_example",
				Severity:    "medium",
				Declaration: graph.Span{Path: "test_example.py", Line: 1},
				Findings: []engine.Finding{
					{
						ID:       "fnd1",
						Rule:     query.Rule{ID: "T405", Title: "Constant check", Claim: "cannot_fail", Severity: "medium"},
						Evidence: "True",
						Span:     graph.Span{Path: "test_example.py", Line: 2},
					},
				},
			},
		},
	}
	whyNot := &engine.WhyNotReport{
		RuleID: "T405",
		Path:   "test_example.py",
		Test:   "test_example",
		Bindings: []engine.WhyNotBinding{
			{
				SubjectID:      "check#0",
				Span:           graph.Span{Path: "test_example.py", Line: 2},
				Truth:          query.True,
				Emitted:        false,
				WithheldReason: "replay withheld",
			},
		},
	}
	factReport := &engine.FactReport{
		Path:     "test_example.py",
		Test:     "test_example",
		Language: "python",
		Span:     graph.Span{Path: "test_example.py", Line: 1},
		Entities: []engine.EntityFacts{
			{
				Kind:  "check",
				Index: 0,
				Label: "assert True",
				Span:  graph.Span{Path: "test_example.py", Line: 2},
				Facts: []engine.FactEntry{{Name: "positive_constant", Truth: query.True}},
			},
		},
	}
	factDiff := &engine.FactDiff{
		Left:  "test_example.py::test_a",
		Right: "test_example.py::test_b",
		Diffs: []engine.FactDiffRow{
			{
				EntityKind:  "check",
				EntityIndex: 0,
				Fact:        "positive_constant",
				Left:        query.True,
				Right:       query.False,
			},
		},
	}
	gated := map[string]bool{"fnd1": true}
	gatedList := []engine.Finding{rep.Groups[0].Findings[0]}

	renderers := []struct {
		name string
		call func(w interface{ Write([]byte) (int, error) }) error
	}{
		{"text", func(w interface{ Write([]byte) (int, error) }) error { return writeText(w, rep, false, gated) }},
		{"markdown", func(w interface{ Write([]byte) (int, error) }) error {
			return writeMarkdown(w, rep, gated, gatedList, true)
		}},
		{"sarif", func(w interface{ Write([]byte) (int, error) }) error { return writeSARIF(w, rep, gated, true) }},
		{"whynot", func(w interface{ Write([]byte) (int, error) }) error { return writeWhyNot(w, whyNot) }},
		{"fact_report", func(w interface{ Write([]byte) (int, error) }) error { return writeFactReport(w, factReport) }},
		{"fact_diff", func(w interface{ Write([]byte) (int, error) }) error { return writeFactDiff(w, factDiff) }},
	}

	for _, r := range renderers {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			var okBuf bytes.Buffer
			if err := r.call(&okBuf); err != nil {
				t.Fatalf("healthy sink failed: %v", err)
			}
			if okBuf.Len() == 0 {
				t.Fatal("healthy sink produced empty output")
			}

			immediate := &failingWriter{limit: 0, err: sentinel}
			if err := r.call(immediate); !errors.Is(err, sentinel) {
				t.Fatalf("immediate failing writer error = %v, want %v", err, sentinel)
			}

			afterPrefix := &failingWriter{limit: min(16, okBuf.Len()/2), err: sentinel}
			if err := r.call(afterPrefix); !errors.Is(err, sentinel) {
				t.Fatalf("fail-after-prefix writer error = %v, want %v", err, sentinel)
			}
		})
	}
}

func TestRunReportWriteErrorsMapToNonGateExit(t *testing.T) {
	dir := t.TempDir()
	src := "def test_one():\n    assert True\n\ndef test_two():\n    assert 1 == 2\n"
	testFile := filepath.Join(dir, "test_sample.py")
	if err := os.WriteFile(testFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("controlled stdout failure")

	cases := []struct {
		name string
		args []string
	}{
		{"facts_text", []string{"facts", testFile + "::test_one"}},
		{"facts_diff_text", []string{"facts", "--diff", testFile + "::test_one", testFile + "::test_two"}},
		{"explain_rule_text", []string{"explain", "--rule", "T405", testFile + "::test_one"}},
		{"scan_text", []string{"scan", testFile}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var okBuf bytes.Buffer
			if err := runTo(tc.args, &okBuf); err != nil {
				t.Fatalf("healthy writer runTo(%v) = %v, want nil", tc.args, err)
			}
			if exitCode(nil) != 0 || okBuf.Len() == 0 {
				t.Fatalf("healthy writer produced empty output or bad exit code")
			}

			err := runTo(tc.args, &failingWriter{limit: 0, err: sentinel})
			if !errors.Is(err, sentinel) {
				t.Fatalf("failing writer runTo(%v) = %v, want %v", tc.args, err, sentinel)
			}
			if got := exitCode(err); got != 2 {
				t.Fatalf("exitCode(%v) = %d, want 2 (non-gate error)", err, got)
			}
		})
	}
	if got := exitCode(gateError{count: 1}); got != 1 {
		t.Fatalf("exitCode(gateError) = %d, want 1", got)
	}
}
