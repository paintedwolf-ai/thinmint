package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func exampleReport(private string) *engine.Report {
	span := graph.Span{Path: private, Line: 3, Column: 4}
	ruleSpan := query.Span{File: private, Line: 1, Column: 1}
	rule := query.Rule{ID: "T1", Span: ruleSpan, Severity: "medium", Title: private, Advice: private, Risk: private}
	finding := engine.Finding{
		ID:       "f-" + private,
		Rule:     rule,
		Evidence: private,
		Span:     span,
		Related:  []graph.Span{{Path: private, Line: 1}},
		Witness: &engine.Witness{
			Type:        "typed_value",
			Value:       private,
			Assumptions: private,
		},
		Assumed: []graph.Assumption{{Reason: private, Name: private, Span: span}},
		Proof:   []query.Step{{Op: private, Args: []string{private}, Span: ruleSpan, Truth: query.True}},
	}
	group := &engine.Group{ID: "g-" + private, Test: private, Declaration: span, Severity: "medium", Reasons: []string{private}, Findings: []engine.Finding{finding}}
	return &engine.Report{
		Run:         engine.Run{Version: "1", Source: private, Catalog: private, Base: private, Warnings: []string{private}},
		Groups:      []*engine.Group{group},
		Diagnostics: []engine.Diagnostic{{Test: private, Declaration: span, Language: "py", Framework: "pytest", Causes: []engine.Cause{{Reason: "unknown", Site: span}}}},
	}
}

func TestRemovedFormatsRejected(t *testing.T) {
	for _, fmtName := range []string{"html", "jsonl", "diagnostics"} {
		if err := run([]string{"scan", "--format", fmtName}); err == nil {
			t.Fatalf("expected invalid format error for %q", fmtName)
		}
	}
}

func TestSARIFEvidenceAndIncompleteScan(t *testing.T) {
	var out bytes.Buffer
	report := exampleReport("bad #1?%.go")
	if err := writeSARIF(&out, report, nil); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Runs []struct {
			Invocations []struct{ ToolExecutionNotifications []any }
			Results     []struct {
				PartialFingerprints map[string]string
				Locations           []struct {
					PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
				}
				RelatedLocations []any
				CodeFlows        []struct{ ThreadFlows []struct{ Locations []any } }
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Runs) != 1 || len(s.Runs[0].Results) != 1 || len(s.Runs[0].Invocations) != 1 || len(s.Runs[0].Invocations[0].ToolExecutionNotifications) != 2 {
		t.Fatal(s)
	}
	result := s.Runs[0].Results[0]
	if len(result.Locations) != 1 || result.Locations[0].PhysicalLocation.ArtifactLocation.URI != "./bad%20%231%3F%25.go" || result.PartialFingerprints["thinmint/v1"] != report.Groups[0].Findings[0].ID || len(result.RelatedLocations) != 1 || len(result.CodeFlows) != 1 || len(result.CodeFlows[0].ThreadFlows) != 1 || len(result.CodeFlows[0].ThreadFlows[0].Locations) != 2 {
		t.Fatal(result)
	}
}

func captureRun(t *testing.T, args []string) (stdout, stderr string, err error) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outR, outW, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	errR, errW, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	os.Stdout, os.Stderr = outW, errW
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()

	err = run(args)
	_ = outW.Close()
	_ = errW.Close()
	outBytes, _ := io.ReadAll(outR)
	errBytes, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(outBytes), string(errBytes), err
}

func TestDefaultScanOutputQuietAndFinding(t *testing.T) {
	t.Run("quiet_run_with_routine_unresolved_is_quiet", func(t *testing.T) {
		dir := t.TempDir()
		src := `def test_clean():
    helper()
    assert compute(1) == 2
`
		if err := os.WriteFile(filepath.Join(dir, "test_quiet.py"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := captureRun(t, []string{"scan", "--workers", "1", dir})
		if err != nil {
			t.Fatalf("unexpected error: %v (stderr=%q)", err, stderr)
		}
		if stdout != "" || stderr != "" {
			t.Fatalf("quiet scan should produce empty stdout and stderr;\nstdout=%q\nstderr=%q", stdout, stderr)
		}
	})

	t.Run("useful_finding_omits_routine_unresolved_noise", func(t *testing.T) {
		dir := t.TempDir()
		src := `def test_always_passes():
    assert True

def test_clean():
    helper()
    assert compute(1) == 2
`
		if err := os.WriteFile(filepath.Join(dir, "test_finding.py"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := captureRun(t, []string{"scan", "--workers", "1", dir})
		if err != nil {
			t.Fatalf("unexpected error: %v (stderr=%q)", err, stderr)
		}
		if stderr != "" {
			t.Fatalf("default scan with finding should not emit routine stderr totals:\nstderr=%q", stderr)
		}
		if !strings.Contains(stdout, "test_always_passes") || !strings.Contains(stdout, "assert True") {
			t.Fatalf("expected finding location and evidence on stdout:\n%s", stdout)
		}
		for _, noise := range []string{"Not analyzed:", "Top causes:", "unresolved tests"} {
			if strings.Contains(stdout, noise) {
				t.Fatalf("default output should omit %q:\n%s", noise, stdout)
			}
		}
	})

	t.Run("unsupported_not_duplicated_across_stdout_and_stderr", func(t *testing.T) {
		var buf bytes.Buffer
		rep := &engine.Report{
			Run: engine.Run{
				Files:      1,
				Tests:      0,
				Warnings:   []string{"thinmint does not support Perl"},
				Unresolved: 1,
				Unknowns:   engine.UnknownSummary{Causes: map[string]int{"unsupported": 1}},
			},
		}
		writeText(&buf, rep, false, nil)
		if buf.String() != "" {
			t.Fatalf("writeText should not duplicate NotSupported or emit routine unresolved totals, got:\n%q", buf.String())
		}
	})
}
