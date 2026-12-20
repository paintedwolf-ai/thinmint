package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSARIFLevelsAndMarkdown(t *testing.T) {
	rep := &engine.Report{
		Run: engine.Run{Version: "test", Files: 1, Tests: 2, Checks: 2},
		Groups: []*engine.Group{
			{
				ID:   "g1",
				Test: "test_const",
				Findings: []engine.Finding{
					{
						ID:             "fid-1",
						Rule:           query.Rule{ID: "T405", Title: "Always true", Claim: "cannot_fail", Severity: "high", Advice: "Fix it."},
						Evidence:       "assert True",
						Recommendation: "Fix it.",
						Span:           graph.Span{Path: "test_a.py", Line: 3},
					},
				},
			},
			{
				ID:   "g2",
				Test: "test_weak",
				Findings: []engine.Finding{
					{
						ID:             "fid-2",
						Rule:           query.Rule{ID: "T101", Title: "Weak check", Claim: "admits", Severity: "medium", Advice: "Check value."},
						Evidence:       "assert x is not None",
						Recommendation: "Add an equality check.",
						Span:           graph.Span{Path: "test_a.py", Line: 7},
					},
				},
			},
		},
	}

	var sarifBuf bytes.Buffer
	if err := writeSARIF(&sarifBuf, rep, map[string]bool{"fid-1": true}); err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Runs []struct {
			Results []struct {
				RuleID string `json:"ruleId"`
				Level  string `json:"level"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sarifBuf.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if got := parsed.Runs[0].Results[0].Level; got != "error" {
		t.Fatalf("expected gated cannot_fail SARIF level error, got %q", got)
	}
	if got := parsed.Runs[0].Results[1].Level; got != "note" {
		t.Fatalf("expected admits SARIF level note, got %q", got)
	}

	var mdBuf bytes.Buffer
	if err := writeMarkdown(&mdBuf, rep, map[string]bool{"fid-1": true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mdBuf.String(), "Gate: **failed**") || !strings.Contains(mdBuf.String(), "T405") {
		t.Fatalf("unexpected markdown summary:\n%s", mdBuf.String())
	}
}

func TestGateExitErrorOnCannotFail(t *testing.T) {
	dir := t.TempDir()
	testFile := filepath.Join(dir, "test_gate.py")
	if err := os.WriteFile(testFile, []byte("def test_always_true():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"add", "test_gate.py"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	err = run([]string{"scan", "--gate", "--format", "markdown", "."})
	var ge gateError
	if !errors.As(err, &ge) || ge.count < 1 {
		t.Fatalf("expected gateError with count>=1, got %v", err)
	}
}
