package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestTextClaimOrderOmitsRoutineUnresolvedTotals(t *testing.T) {
	rep := &engine.Report{
		Run: engine.Run{
			Version:    "test",
			Files:      1,
			Tests:      4,
			Checks:     2,
			Unresolved: 2,
			Unknowns: engine.UnknownSummary{
				Causes: map[string]int{"unresolved helper": 2},
			},
		},
		Groups: []*engine.Group{
			{
				ID:          "g-admits",
				Test:        "test_shape",
				Severity:    "high",
				Declaration: graph.Span{Path: "test_a.py", Line: 10},
				Findings: []engine.Finding{
					{
						ID:             "fid-admits",
						Rule:           query.Rule{ID: "R_ADMITS", Title: "Weak check", Claim: "admits", Severity: "high", Advice: "Check contents."},
						Evidence:       "len(x) == 2",
						Recommendation: `If contents matter, add a membership check that rejects ["", ""].`,
						Span:           graph.Span{Path: "test_a.py", Line: 12},
					},
				},
			},
			{
				ID:          "g-certain",
				Test:        "test_const",
				Severity:    "low",
				Declaration: graph.Span{Path: "test_a.py", Line: 20},
				Findings: []engine.Finding{
					{
						ID:             "fid-certain",
						Rule:           query.Rule{ID: "R_CERTAIN", Title: "Always true", Claim: "cannot_fail", Severity: "low", Advice: "Fix it."},
						Evidence:       "assert True",
						Recommendation: "Replace the constant condition.",
						Span:           graph.Span{Path: "test_a.py", Line: 21},
					},
				},
			},
		},
	}

	var textBuf bytes.Buffer
	writeText(&textBuf, rep, false, nil)
	out := textBuf.String()
	idxCertain := strings.Index(out, "R_CERTAIN")
	idxAdmits := strings.Index(out, "R_ADMITS")
	if idxCertain < 0 || idxAdmits < 0 || idxCertain > idxAdmits {
		t.Fatalf("expected cannot_fail before admits in text report:\n%s", out)
	}
	if !strings.Contains(out, "test_a.py:21") || !strings.Contains(out, "test_a.py:12") {
		t.Fatalf("expected primary finding spans in text report:\n%s", out)
	}
	if strings.Contains(out, "unresolved helper") {
		t.Fatalf("default text output should omit routine unresolved causes, got:\n%s", out)
	}
	// Verify r.Groups slice itself was not reordered (JSON/SARIF keep severity order).
	if rep.Groups[0].ID != "g-admits" {
		t.Fatalf("writeText mutated Report.Groups order")
	}
}

func TestSARIFLevelsSuppressionsAndMarkdownParts(t *testing.T) {
	ackFinding := engine.Finding{
		ID:             "fid-ack",
		Rule:           query.Rule{ID: "R_CERTAIN", Title: "Always true", Claim: "cannot_fail", Severity: "high", Advice: "Fix it."},
		Evidence:       "assert True",
		Recommendation: "Fix it.",
		Span:           graph.Span{Path: "test_a.py", Line: 15},
	}
	ackGroup := &engine.Group{ID: "g-ack", Test: "test_smoke", Declaration: graph.Span{Path: "test_a.py", Line: 14}}
	rep := &engine.Report{
		Run: engine.Run{
			Version:             "test",
			Base:                "abc123",
			Files:               1,
			Tests:               3,
			Checks:              3,
			Unresolved:          1,
			Acknowledged:        1,
			AcknowledgedCertain: 1,
			OmittedGroups:       2,
			Unknowns:            engine.UnknownSummary{Causes: map[string]int{"dynamic call": 1}},
		},
		Groups: []*engine.Group{
			{
				ID:   "g1",
				Test: "test_const",
				Findings: []engine.Finding{
					{
						ID:             "fid-1",
						Rule:           query.Rule{ID: "R_GATE", Title: "Always true", Claim: "cannot_fail", Gate: true, Severity: "high", Advice: "Fix it."},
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
						Rule:           query.Rule{ID: "R_ADMITS", Title: "Weak check", Claim: "admits", Severity: "medium", Advice: "Check value."},
						Evidence:       "assert x is not None",
						Recommendation: "If value matters, add an equality check.",
						Span:           graph.Span{Path: "test_a.py", Line: 7},
					},
				},
			},
		},
		Acknowledged: []engine.AcknowledgedFinding{
			{
				ID:      "fid-ack",
				RuleID:  "R_CERTAIN",
				Claim:   "cannot_fail",
				Test:    "test_smoke",
				Reason:  "Intentional smoke test",
				Finding: &ackFinding,
				Group:   ackGroup,
			},
		},
		StaleAcknowledgements: []engine.Acknowledgement{{ID: "fid-stale", Reason: "old"}},
		Resolved: []engine.ResolvedFinding{
			{ID: "fid-old", RuleID: "R_GATE", Title: "Always true", Claim: "cannot_fail", Test: "test_fixed", Span: graph.Span{Path: "test_a.py", Line: 30}},
		},
		NewlyUnresolved: []engine.UnresolvedChange{
			{Test: "test_hidden", Span: graph.Span{Path: "test_a.py", Line: 40}, Reasons: []string{"dynamic call"}},
		},
	}

	var sarifBuf bytes.Buffer
	if err := writeSARIF(&sarifBuf, rep, map[string]bool{"fid-1": true}, true); err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Rules []struct {
						ID   string `json:"id"`
						Help struct {
							Text     string `json:"text"`
							Markdown string `json:"markdown"`
						} `json:"help"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Invocations []struct {
				ExecutionSuccessful        bool `json:"executionSuccessful"`
				ToolExecutionNotifications []struct {
					Message struct {
						Text string `json:"text"`
					} `json:"message"`
				} `json:"toolExecutionNotifications"`
			} `json:"invocations"`
			Results []struct {
				RuleID       string         `json:"ruleId"`
				Level        string         `json:"level"`
				Properties   map[string]any `json:"properties"`
				Suppressions []struct {
					Kind          string `json:"kind"`
					Justification string `json:"justification"`
				} `json:"suppressions"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sarifBuf.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	run0 := parsed.Runs[0]
	if len(run0.Results) != 3 {
		t.Fatalf("expected 3 SARIF results (2 active + 1 suppressed), got %d", len(run0.Results))
	}
	if run0.Results[0].Level != "error" || run0.Results[0].Properties["id"] != "fid-1" {
		t.Fatalf("expected gated result level=error with properties.id=fid-1, got %+v", run0.Results[0])
	}
	if run0.Results[1].Level != "note" {
		t.Fatalf("expected admits SARIF level note, got %q", run0.Results[1].Level)
	}
	if run0.Results[2].Level != "warning" || len(run0.Results[2].Suppressions) != 1 || run0.Results[2].Suppressions[0].Justification != "Intentional smoke test" {
		t.Fatalf("expected acknowledged cannot_fail SARIF level warning with suppression, got %+v", run0.Results[2])
	}
	if run0.Tool.Driver.Rules[0].Help.Markdown == "" {
		t.Fatalf("expected SARIF rule help.markdown to be populated")
	}
	if !run0.Invocations[0].ExecutionSuccessful || !strings.Contains(run0.Invocations[0].ToolExecutionNotifications[0].Message.Text, "dynamic call (1)") {
		t.Fatalf("expected partial scan notification with cause count, got %+v", run0.Invocations[0])
	}

	var mdBuf bytes.Buffer
	if err := writeMarkdown(&mdBuf, rep, map[string]bool{"fid-1": true}, rep.GateFindings(true), true); err != nil {
		t.Fatal(err)
	}
	md := mdBuf.String()
	for _, want := range []string{
		"Gate: **failed**",
		"### Gate failures",
		"### New findings",
		"2 more finding group(s) omitted by `--limit`",
		"### Resolved findings",
		"### Newly unresolved tests",
		"### Acknowledgements",
		"fid-stale",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected markdown summary to contain %q, got:\n%s", want, md)
		}
	}
	if strings.Contains(md, "· Unresolved:") {
		t.Fatalf("markdown summary should omit routine unresolved totals, got:\n%s", md)
	}
}

func TestReferencePipelinesAndGateContract(t *testing.T) {
	dir := t.TempDir()
	gatingRules := `schema: thinmint.rules/v1
rules:
- id: G405
  title: True constant
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: item
    where:
      call: [check.positive_constant, item]
  witness: source_span
  risk: The condition always passes, even when the behavior under test is wrong.
  advice: Replace the constant condition with a check on the computed result.
`
	rulesPath := filepath.Join(t.TempDir(), "gating.yaml")
	if err := os.WriteFile(rulesPath, []byte(gatingRules), 0o600); err != nil {
		t.Fatal(err)
	}

	// Base commit: one clean test and one pre-existing broken test.
	baseTest := "def test_preexisting():\n    assert True\n\ndef test_good():\n    assert 1 == int('1')\n"
	if err := os.WriteFile(filepath.Join(dir, "test_app.py"), []byte(baseTest), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", "test_app.py")
	runGit(t, dir, "commit", "-q", "-m", "base")
	baseSHA := runGit(t, dir, "rev-parse", "HEAD")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	// 1. Change that touches no test declaration -> gate passes (exit 0).
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--gate", "--format", "markdown", "."}); err != nil {
		t.Fatalf("expected exit 0 when no test declarations changed, got %v", err)
	}

	// 2. Add a new broken test -> without --gate exits 0 (advisory SARIF & Markdown), with --gate exits 1.
	updatedTest := baseTest + "\ndef test_new_broken():\n    assert (1 == 2, 'msg')\n"
	if err := os.WriteFile(filepath.Join(dir, "test_app.py"), []byte(updatedTest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--format", "sarif", "."}); err != nil {
		t.Fatalf("advisory SARIF without --gate should exit 0, got %v", err)
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--format", "markdown", "."}); err != nil {
		t.Fatalf("advisory Markdown without --gate should exit 0, got %v", err)
	}
	err = run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--gate", "--format", "markdown", "."})
	var ge gateError
	if !errors.As(err, &ge) || ge.count != 1 {
		t.Fatalf("expected gateError with count=1 on new broken test, got %v", err)
	}

	// 3. Unknown revision exits with non-gateError (exit 2) under every format.
	for _, fmtName := range []string{"text", "json", "sarif", "markdown"} {
		err := run([]string{"scan", "--changed", "nonexistent-rev-xyz", "--format", fmtName, "."})
		if err == nil {
			t.Fatalf("format %s: expected error on unknown revision", fmtName)
		}
		if errors.As(err, &ge) {
			t.Fatalf("format %s: unknown revision must be fatal (exit 2), not gateError (exit 1)", fmtName)
		}
	}
}

func TestGatePairedConditionsAndLimitInvariance(t *testing.T) {
	rules := `schema: thinmint.rules/v1
rules:
- id: G_LOW
  title: Low severity gated constant
  scope: test
  severity: low
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: item
    where:
      call: [check.positive_constant, item]
  witness: source_span
  risk: Constant check never fails.
  advice: Replace the constant check.
- id: N_HIGH
  title: High severity non-gated inert
  scope: test
  severity: high
  claim: cannot_fail
  gate: false
  select:
    from: test.checks
    as: item
    where:
      fact: [check_operator, item, inert]
  witness: source_span
  risk: Inert comparison.
  advice: Assert the comparison.
`
	rulesPath := filepath.Join(t.TempDir(), "paired.yaml")
	if err := os.WriteFile(rulesPath, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	// Base commit has:
	// - test_edited: already has `assert True` (pre-existing G_LOW finding)
	// - test_will_fix: has `assert True` (will be fixed -> Resolved)
	// - test_will_hide: clean test (will become unresolved -> NewlyUnresolved)
	basePy := `def test_edited():
    assert True

def test_will_fix():
    assert True

def test_will_hide():
    x = 1
    assert x == 1
`
	if err := os.WriteFile(filepath.Join(dir, "test_suite.py"), []byte(basePy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "add", "test_suite.py")
	runGit(t, dir, "commit", "-q", "-m", "base")
	baseSHA := runGit(t, dir, "rev-parse", "HEAD")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	// (b) Opted-out high-priority cannot_fail rule (gate: false) + (e) unresolved test -> exit 0.
	onlyOptedOut := basePy + `
def test_inert_only():
    1 == 2

def test_unresolved():
    exec("assert True")
`
	if err := os.WriteFile(filepath.Join(dir, "test_suite.py"), []byte(onlyOptedOut), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--gate", "--format", "json", "."}); err != nil {
		t.Fatalf("expected exit 0 for gate:false high-severity rule and unresolved test, got %v", err)
	}

	// (a) & (c) Edited test with BOTH unchanged finding (assert True) AND new finding (assert (1 == 2, 'm')),
	// plus resolved finding in test_will_fix, plus newly unresolved in test_will_hide,
	// plus second gating test test_second_gate to test --limit 1 invariance!
	editedPy := `def compute():
    return 1

def test_edited():
    assert True
    assert (1 == 2, "msg")

def test_will_fix():
    x = compute()
    assert x == 1

def test_will_hide():
    exec("x = 1")

def test_second_gate():
    assert ("always", "truthy")
`
	if err := os.WriteFile(filepath.Join(dir, "test_suite.py"), []byte(editedPy), 0o600); err != nil {
		t.Fatal(err)
	}

	// Scan via engine directly to verify Resolved, NewlyUnresolved, and exact gated IDs.
	plan, err := compile(rulesPath, false)
	if err != nil {
		t.Fatal(err)
	}
	repFull, err := engine.Scan(plan, engine.Options{Base: baseSHA, Direct: true, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	gatedFull := repFull.GateFindings(true)
	// test_edited has 1 unchanged + 1 new => only 1 gated; test_second_gate has 1 new => total 2 gated!
	if len(gatedFull) != 2 {
		t.Fatalf("expected exactly 2 new gated findings (excluding unchanged assert True), got %d: %+v", len(gatedFull), gatedFull)
	}
	if len(repFull.Resolved) == 0 {
		t.Fatalf("expected resolved finding for fixed test_will_fix, got none")
	}
	if len(repFull.NewlyUnresolved) == 0 {
		t.Fatalf("expected newly unresolved declaration for test_will_hide, got none")
	}

	// Markdown escaping + resolved + newly unresolved check.
	var mdBuf bytes.Buffer
	gatedMap := map[string]bool{}
	for _, f := range gatedFull {
		gatedMap[f.ID] = true
	}
	if err := writeMarkdown(&mdBuf, repFull, gatedMap, gatedFull, true); err != nil {
		t.Fatal(err)
	}
	md := mdBuf.String()
	if !strings.Contains(md, "### Resolved findings") || !strings.Contains(md, "test_will_fix") {
		t.Fatalf("expected resolved finding in markdown:\n%s", md)
	}
	if !strings.Contains(md, "### Newly unresolved tests") || !strings.Contains(md, "test_will_hide") {
		t.Fatalf("expected newly unresolved test in markdown:\n%s", md)
	}

	// Acknowledge the FIRST gating finding and run with --limit 1 across all 4 formats:
	// the second gating finding MUST still fail the gate (count == 1) regardless of --limit or --format!
	ackYAML := "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + gatedFull[0].ID + "\n    reason: Intentional\n"
	ackPath := filepath.Join(t.TempDir(), "ack.yaml")
	if err := os.WriteFile(ackPath, []byte(ackYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []string{"0", "1"} {
		for _, fmtName := range []string{"text", "json", "sarif", "markdown"} {
			err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--acknowledged", ackPath, "--limit", limit, "--gate", "--format", fmtName, "."})
			var ge gateError
			if !errors.As(err, &ge) || ge.count != 1 {
				t.Fatalf("limit=%s format=%s: expected gateError count=1, got %v", limit, fmtName, err)
			}
		}
	}

	// (d) Acknowledge BOTH gating findings -> exits 0!
	ackBoth := "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + gatedFull[0].ID + "\n    reason: Intentional 1\n  - id: " + gatedFull[1].ID + "\n    reason: Intentional 2\n"
	if err := os.WriteFile(ackPath, []byte(ackBoth), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--acknowledged", ackPath, "--limit", "1", "--gate", "--format", "markdown", "."}); err != nil {
		t.Fatalf("expected exit 0 when all gating findings are acknowledged, got %v", err)
	}
}

func TestMarkdownEscapesUntrustedText(t *testing.T) {
	rep := &engine.Report{
		Run: engine.Run{Version: "test", Files: 1, Tests: 1, Checks: 1},
		Groups: []*engine.Group{
			{
				ID:   "g1",
				Test: "test|pipe`tick\x1b[31m<script>",
				Findings: []engine.Finding{
					{
						ID:             "fid-esc",
						Rule:           query.Rule{ID: "R1", Claim: "cannot_fail", Advice: "Fix | `x` <tag>"},
						Recommendation: "Fix | `x` <tag>\nline2",
						Span:           graph.Span{Path: "dir|a/test`b.py", Line: 1},
					},
				},
			},
		},
	}
	var buf bytes.Buffer
	if err := writeMarkdown(&buf, rep, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "<script>") || strings.Contains(out, "<tag>") || strings.Contains(out, "\x1b") {
		t.Fatalf("markdown failed to escape HTML/control chars:\n%s", out)
	}
	if !strings.Contains(out, `\|`) {
		t.Fatalf("markdown failed to escape pipe character:\n%s", out)
	}
}

func TestBinaryExitCodes012(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	gatingRules := `schema: thinmint.rules/v1
rules:
- id: G405
  title: True constant
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: item
    where:
      call: [check.positive_constant, item]
  witness: source_span
  risk: The condition always passes, even when the behavior under test is wrong.
  advice: Replace the constant condition.
`
	rulesPath := filepath.Join(t.TempDir(), "gating.yaml")
	if err := os.WriteFile(rulesPath, []byte(gatingRules), 0o600); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "test_exit.py"), []byte("def test_ok():\n    assert 1 == int('1')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "test_exit.py")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	// Introduce a new cannot_fail finding.
	if err := os.WriteFile(filepath.Join(repo, "test_exit.py"), []byte("def test_ok():\n    assert 1 == int('1')\n\ndef test_bad():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runBin := func(args ...string) (int, string) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = repo
		out, err := cmd.Output()
		if err == nil {
			return 0, string(out)
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), string(out)
		}
		t.Fatalf("exec %v: %v", args, err)
		return -1, ""
	}

	// Exit 0: advisory scan without --gate even when gating finding exists.
	if code, out := runBin("scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--format", "markdown", "."); code != 0 || !strings.Contains(out, "G405") {
		t.Fatalf("expected exit 0 with markdown output, got code=%d out=%s", code, out)
	}

	// Exit 1: --gate fails on new unacknowledged cannot_fail finding, still emitting valid Markdown on stdout.
	if code, out := runBin("scan", "--rules-file", rulesPath, "--changed", baseSHA, "--direct", "--gate", "--format", "markdown", "."); code != 1 || !strings.Contains(out, "Gate: **failed**") {
		t.Fatalf("expected exit 1 with failed gate markdown, got code=%d out=%s", code, out)
	}

	// Exit 2: fatal request (unknown revision).
	if code, _ := runBin("scan", "--changed", "does-not-exist-rev", "--gate", "--format", "markdown", "."); code != 2 {
		t.Fatalf("expected exit 2 on unknown revision, got code=%d", code)
	}
}

func TestEndToEndRM03AbstentionUnresolvedNotResolvedAndClaimLimit(t *testing.T) {
	// 1. RM03 end-to-end through engine.Scan: input arg "42" in parse("42") and
	// size bound 2 in len(res) == 2 must NOT be treated as whole-result expectations;
	// RecommendedCheck must abstain ("").
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "cart.py"), []byte("def parse(s):\n    return [s, s]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	basePy := `from cart import parse

def test_shape_only():
    res = parse("42")
    assert len(res) == 2

def test_becomes_unresolved():
    assert True

def test_low_certain():
    assert True
`
	if err := os.WriteFile(filepath.Join(repo, "test_e2e.py"), []byte(basePy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "cart.py", "test_e2e.py")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	bundledPlan := bundledPlanForTests(t)
	repBundled, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	foundAdmits := 0
	for _, g := range repBundled.Groups {
		if g.Test == "test_shape_only" {
			for _, f := range g.Findings {
				if f.Rule.Claim == "admits" {
					foundAdmits++
					if f.Witness == nil || f.Witness.ValidatedValue == "" {
						t.Fatalf("expected validated witness on %s in test_shape_only, got %+v", f.Rule.ID, f.Witness)
					}
					if f.RecommendedCheck != "" {
						t.Fatalf("expected RM03 abstention for parse(\"42\") + len(res)==2, got RecommendedCheck=%q", f.RecommendedCheck)
					}
				}
			}
		}
	}
	if foundAdmits == 0 {
		t.Fatalf("expected at least one admits finding on test_shape_only (avoid vacuous pass); got groups=%+v", repBundled.Groups)
	}

	// 2. RM08: a test that had a finding at BASE and becomes unresolved MUST appear
	// in NewlyUnresolved and MUST NOT be falsely reported as Resolved.
	editedPy := `from cart import parse

def test_shape_only():
    res = parse("42")
    assert len(res) == 2

def test_becomes_unresolved():
    exec("assert True")

def test_low_certain():
    assert True
`
	if err := os.WriteFile(filepath.Join(repo, "test_e2e.py"), []byte(editedPy), 0o600); err != nil {
		t.Fatal(err)
	}
	repChanged, err := engine.Scan(bundledPlan, engine.Options{Base: baseSHA, Direct: true, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(repChanged.NewlyUnresolved) == 0 {
		t.Fatalf("expected test_becomes_unresolved in NewlyUnresolved, got none")
	}
	for _, res := range repChanged.Resolved {
		if res.Test == "test_becomes_unresolved" {
			t.Fatalf("test_becomes_unresolved became unresolved and must NOT be reported as Resolved: %+v", res)
		}
	}

	// 3. --limit 1 claim ordering: high-severity admits vs low-severity cannot_fail.
	competingRules := `schema: thinmint.rules/v1
rules:
- id: C_HIGH_ADMITS
  title: High severity admits
  scope: test
  severity: high
  claim: admits
  select:
    from: test.constraints
    as: link
    where:
      fact: [establishes, link, cardinality]
  witness: observation_trace
  risk: Size only.
  advice: If contents matter, check them.
- id: C_LOW_CERTAIN
  title: Low severity certain
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      call: [check.positive_constant, item]
  witness: source_span
  risk: Constant check.
  advice: Replace constant check.
`
	compPath := filepath.Join(t.TempDir(), "competing.yaml")
	if err := os.WriteFile(compPath, []byte(competingRules), 0o600); err != nil {
		t.Fatal(err)
	}
	compPlan, err := compile(compPath, false)
	if err != nil {
		t.Fatal(err)
	}
	// With OrderByClaim=true (text/markdown) and Limit=1, cannot_fail wins over high-severity admits.
	repClaim, err := engine.Scan(compPlan, engine.Options{Severity: "low", Limit: 1, OrderByClaim: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(repClaim.Groups) != 1 || repClaim.Groups[0].Findings[0].Rule.Claim != "cannot_fail" {
		t.Fatalf("expected cannot_fail first under OrderByClaim+Limit=1, got %+v", repClaim.Groups)
	}
	// With OrderByClaim=false (json/sarif) and Limit=1, severity order keeps high-severity admits first.
	repSev, err := engine.Scan(compPlan, engine.Options{Severity: "low", Limit: 1, OrderByClaim: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(repSev.Groups) != 1 || repSev.Groups[0].Findings[0].Rule.Claim != "admits" {
		t.Fatalf("expected high-severity admits first under default JSON/SARIF order+Limit=1, got %+v", repSev.Groups)
	}
}

func TestEndToEndRM03SiblingGroundingAndUnrelatedControl(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)

	// Positive: sibling case calls exact same production target with identical
	// arguments and asserts equality against ["a", "b"], proving membership rejects ["", ""].
	posRepo := t.TempDir()
	prodPy := "def totals(c):\n    return ['a', 'b']\n\ndef other_totals(c):\n    return ['a', 'b']\n"
	if err := os.WriteFile(filepath.Join(posRepo, "cart.py"), []byte(prodPy), 0o600); err != nil {
		t.Fatal(err)
	}
	posPy := `from cart import totals

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2

def test_totals_contents():
    items = totals("cart")
    assert items == ["a", "b"]
`
	if err := os.WriteFile(filepath.Join(posRepo, "test_sibling.py"), []byte(posPy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, posRepo, "init", "-q")
	runGit(t, posRepo, "add", "cart.py", "test_sibling.py")
	runGit(t, posRepo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(posRepo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	repPos, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	matchedPos := 0
	for _, g := range repPos.Groups {
		if g.Test != "test_totals_size" {
			continue
		}
		for _, f := range g.Findings {
			if f.Rule.Claim == "admits" && f.Witness != nil && f.Witness.ValidatedValue != "" {
				matchedPos++
				if f.RecommendedCheck != "membership" {
					t.Fatalf("sibling-grounded size check expected RecommendedCheck=membership, got %q (witness=%+v)", f.RecommendedCheck, f.Witness)
				}
				if !strings.HasPrefix(f.Witness.GroundSite, "test_sibling.py:") {
					t.Fatalf("expected sibling expectation location in Witness.GroundSite, got %q", f.Witness.GroundSite)
				}
			}
		}
	}
	if matchedPos == 0 {
		t.Fatalf("expected admits finding with validated witness on test_totals_size, got groups=%+v", repPos.Groups)
	}

	// Controls: separate each unrelated/shadowed sibling case into its own repo
	// so each independently proves abstention while retaining the underlying finding.
	controlCases := []struct {
		name string
		src  string
	}{
		{
			name: "different_target",
			src: `from cart import totals, other_totals

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2

def test_other_call():
    items = other_totals("cart")
    assert items == ["a", "b"]
`,
		},
		{
			name: "different_argument",
			src: `from cart import totals

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2

def test_other_arg():
    items = totals("other_cart")
    assert items == ["a", "b"]
`,
		},
		{
			name: "nested_def_shadow",
			src: `from cart import totals

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2

def test_shadowed_same_spelling():
    def totals(c):
        return ["a", "b"]
    items = totals("cart")
    assert items == ["a", "b"]
`,
		},
	}
	for _, tc := range controlCases {
		t.Run(tc.name, func(t *testing.T) {
			ctrlRepo := t.TempDir()
			if err := os.WriteFile(filepath.Join(ctrlRepo, "cart.py"), []byte(prodPy), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ctrlRepo, "test_sibling.py"), []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			runGit(t, ctrlRepo, "init", "-q")
			runGit(t, ctrlRepo, "add", "cart.py", "test_sibling.py")
			runGit(t, ctrlRepo, "commit", "-q", "-m", "init")
			if err := os.Chdir(ctrlRepo); err != nil {
				t.Fatal(err)
			}
			repCtrl, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
			if err != nil {
				t.Fatal(err)
			}
			matchedCtrl := 0
			for _, g := range repCtrl.Groups {
				if g.Test != "test_totals_size" {
					continue
				}
				for _, f := range g.Findings {
					if f.Rule.Claim == "admits" && f.Witness != nil && f.Witness.ValidatedValue != "" {
						matchedCtrl++
						if f.RecommendedCheck != "" || f.Witness.GroundSite != "" {
							t.Fatalf("%s must abstain, got check=%q ground=%q", tc.name, f.RecommendedCheck, f.Witness.GroundSite)
						}
					}
				}
			}
			if matchedCtrl == 0 {
				t.Fatalf("%s: expected admits finding with validated witness on test_totals_size, got groups=%+v", tc.name, repCtrl.Groups)
			}
		})
	}

	// Control 2: conflicting sibling expectations in BOTH declaration orders -> MUST abstain in both orders.
	conflictOrders := []string{
		`from cart import totals

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2

def test_sibling_a():
    items = totals("cart")
    assert items == ["a", "b"]

def test_sibling_b():
    items = totals("cart")
    assert items == ["c", "d"]
`,
		`from cart import totals

def test_sibling_b():
    items = totals("cart")
    assert items == ["c", "d"]

def test_sibling_a():
    items = totals("cart")
    assert items == ["a", "b"]

def test_totals_size():
    items = totals("cart")
    assert len(items) == 2
`,
	}
	for idx, src := range conflictOrders {
		confRepo := t.TempDir()
		if err := os.WriteFile(filepath.Join(confRepo, "cart.py"), []byte(prodPy), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(confRepo, "test_conflict.py"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, confRepo, "init", "-q")
		runGit(t, confRepo, "add", "cart.py", "test_conflict.py")
		runGit(t, confRepo, "commit", "-q", "-m", "init")
		if err := os.Chdir(confRepo); err != nil {
			t.Fatal(err)
		}
		repConf, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
		if err != nil {
			t.Fatal(err)
		}
		matchedConf := 0
		for _, g := range repConf.Groups {
			if g.Test != "test_totals_size" {
				continue
			}
			for _, f := range g.Findings {
				if f.Rule.Claim == "admits" && f.Witness != nil && f.Witness.ValidatedValue != "" {
					matchedConf++
					if f.RecommendedCheck != "" {
						t.Fatalf("order %d: conflicting sibling expectations must abstain, got %q", idx, f.RecommendedCheck)
					}
				}
			}
		}
		if matchedConf == 0 {
			t.Fatalf("order %d: expected admits finding with validated witness on test_totals_size", idx)
		}
	}
}

func TestEndToEndReplayWithholdsUntypedBranchAndNoCandidate(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	prodPy := `from external import list as imported_list

def totals(c):
    return ["a", "b"]

def untyped(c):
    return external_unknown(c)
`
	shadowedListProd := `from external import list

def shadowed_list(c):
    return list(c)
`
	testPy := `from cart import totals, untyped
from shadowed import shadowed_list

def test_untyped_len():
    res = untyped("cart")
    assert len(res) == 2

def test_imported_list_shadow():
    res = shadowed_list("cart")
    assert len(res) == 2

def test_branch_dependent_fail():
    items = totals("cart")
    assert len(items) == 2
    if items:
        assert False

def test_huge_len():
    items = totals("cart")
    assert len(items) == 1000000
`
	if err := os.WriteFile(filepath.Join(repo, "cart.py"), []byte(prodPy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "shadowed.py"), []byte(shadowedListProd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "test_withhold.py"), []byte(testPy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "cart.py", "shadowed.py", "test_withhold.py")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.Claim == "admits" && f.Rule.Witness == "observation_trace" {
				t.Fatalf("expected observation_trace admits finding to be withheld on %s, got %s witness=%+v", g.Test, f.Rule.ID, f.Witness)
			}
		}
	}

	// Incomplete callee (has unknown call inside body) must NOT ground sibling advice.
	incompRepo := t.TempDir()
	incompProd := `def impure_totals(c):
    log_external(c)
    return ["a", "b"]
`
	incompTest := `from cart import impure_totals

def test_impure_size():
    items = impure_totals("cart")
    assert len(items) == 2

def test_impure_contents():
    items = impure_totals("cart")
    assert items == ["a", "b"]
`
	if err := os.WriteFile(filepath.Join(incompRepo, "cart.py"), []byte(incompProd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incompRepo, "test_impure.py"), []byte(incompTest), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, incompRepo, "init", "-q")
	runGit(t, incompRepo, "add", "cart.py", "test_impure.py")
	runGit(t, incompRepo, "commit", "-q", "-m", "init")
	if err := os.Chdir(incompRepo); err != nil {
		t.Fatal(err)
	}
	repImpure, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range repImpure.Groups {
		if g.Test == "test_impure_size" {
			for _, f := range g.Findings {
				if f.RecommendedCheck != "" || (f.Witness != nil && f.Witness.GroundSite != "") {
					t.Fatalf("incomplete callee must not ground sibling advice, got check=%q witness=%+v", f.RecommendedCheck, f.Witness)
				}
			}
		}
	}
}

func TestEndToEndIsNotEmptyVsIsNotNullReplay(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	javaProd := `package demo;
public class Cart {
    public static String[] items() { return new String[]{"a", "b"}; }
    public static String label() { return "ok"; }
}
`
	javaTest := `package demo;
import static org.assertj.core.api.Assertions.assertThat;
import org.junit.jupiter.api.Test;

public class CartTest {
    @Test
    void testListNotEmpty() {
        assertThat(Cart.items()).isNotEmpty();
    }
    @Test
    void testListNotNull() {
        assertThat(Cart.items()).isNotNull();
    }
    @Test
    void testStringNotEmpty() {
        assertThat(Cart.label()).isNotEmpty();
    }
    @Test
    void testStringNotNull() {
        assertThat(Cart.label()).isNotNull();
    }
}
`
	if err := os.WriteFile(filepath.Join(repo, "Cart.java"), []byte(javaProd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CartTest.java"), []byte(javaTest), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "Cart.java", "CartTest.java")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if _, isWaiting := language.WaitingFor("CartTest.java"); isWaiting {
		if len(rep.Groups) != 0 || !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool { return strings.Contains(w, "not supported yet") }) {
			t.Fatalf("waiting Java surface expected 0 groups and 'not supported yet' warning, got groups=%d warnings=%v", len(rep.Groups), rep.Run.Warnings)
		}
		return
	}
	seen := map[string]*engine.Witness{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.Claim != "admits" || f.Witness == nil {
				continue
			}
			if _, ok := seen[g.Test]; !ok {
				seen[g.Test] = f.Witness
			}
		}
	}
	for _, name := range []string{"CartTest.testListNotEmpty", "CartTest.testListNotNull", "CartTest.testStringNotEmpty", "CartTest.testStringNotNull"} {
		w, ok := seen[name]
		if !ok || !w.Validated {
			t.Fatalf("expected validated admits witness for %s, got %+v (all=%+v)", name, w, seen)
		}
		switch name {
		case "CartTest.testListNotEmpty":
			if w.ValidatedValue == "[]" {
				t.Fatalf("isNotEmpty() on array must NEVER claim [] passes: %+v", w)
			}
		case "CartTest.testListNotNull":
			if w.ValidatedValue != "[]" {
				t.Fatalf("isNotNull() on array expected [] witness, got %+v", w)
			}
		case "CartTest.testStringNotEmpty":
			if w.ValidatedValue == "" {
				t.Fatalf("isNotEmpty() on String must NEVER claim \"\" passes: %+v", w)
			}
		case "CartTest.testStringNotNull":
			if w.ValidatedValue != "" {
				t.Fatalf("isNotNull() on String expected \"\" witness, got %+v", w)
			}
		}
	}
}

func TestEndToEndStrongerMatchersWithholdEmptyWitness(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	// PHP assertNotEmpty rejects "0" as well as "", so it maps to condition
	// and must withhold rather than fabricate an admits witness.
	phpProd := `<?php
class Cart {
    public static function label(): string { return "ok"; }
}
`
	phpTest := `<?php
use PHPUnit\Framework\TestCase;
class CartTest extends TestCase {
    public function testLabelNotEmpty(): void {
        $this->assertNotEmpty(Cart::label());
    }
}
`
	// C# xUnit Single / FluentAssertions ContainSingle / Shouldly ShouldHaveSingleItem
	// and ShouldNotBeNullOrWhiteSpace map to condition and must withhold.
	csTest := `using Xunit;
using FluentAssertions;
using Shouldly;
public class CartCsTest {
    private static string[] Items() => new[] { "a" };
    private static string Label() => "ok";
    [Fact] public void TestSingle() { Assert.Single(Items()); }
    [Fact] public void TestContainSingle() { Items().Should().ContainSingle(); }
    [Fact] public void TestShouldHaveSingleItem() { Items().ShouldHaveSingleItem(); }
    [Fact] public void TestShouldNotBeNullOrWhiteSpace() { Label().ShouldNotBeNullOrWhiteSpace(); }
}
`
	if err := os.WriteFile(filepath.Join(repo, "Cart.php"), []byte(phpProd), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CartTest.php"), []byte(phpTest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "CartCsTest.cs"), []byte(csTest), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "Cart.php", "CartTest.php", "CartCsTest.cs")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.Claim == "admits" {
				t.Fatalf("stronger condition-mapped matcher must withhold admits claim, got %s/%s: %+v", g.Test, f.Rule.ID, f.Witness)
			}
		}
	}
}

// TestStableFindingIDAcrossProductionAndTestLineShifts verifies that inserting
// lines/methods above a resolved callee in a production file and above an
// existing test in a test file preserves Finding.ID stability, produces zero
// false Resolved entries, never labels shifted pre-existing findings as
// "### New findings" in Markdown, and never triggers --gate on shifted
// pre-existing findings.
func TestStableFindingIDAcrossProductionAndTestLineShifts(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	prodV1 := `package demo;
public class Box {
    public static int hashOf(int x) { return x * 31; }
}
`
	testV1 := `package demo;
import static org.junit.jupiter.api.Assertions.assertEquals;
import org.junit.jupiter.api.Test;

public class BoxTest {
    @Test
    public void testSharedHash() {
        assertEquals(Box.hashOf(1), Box.hashOf(1));
    }
}
`
	if err := os.WriteFile(filepath.Join(repo, "Box.java"), []byte(prodV1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "BoxTest.java"), []byte(testV1), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "Box.java", "BoxTest.java")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	baseRep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if _, isWaiting := language.WaitingFor("BoxTest.java"); isWaiting {
		if len(baseRep.Groups) != 0 || !slices.ContainsFunc(baseRep.Run.Warnings, func(w string) bool { return strings.Contains(w, "not supported yet") }) {
			t.Fatalf("waiting Java surface expected 0 groups and 'not supported yet' warning, got groups=%d warnings=%v", len(baseRep.Groups), baseRep.Run.Warnings)
		}
		return
	}
	var baseID string
	for _, g := range baseRep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T605" {
				baseID = f.ID
			}
		}
	}
	if baseID == "" {
		t.Fatalf("expected T605 finding in base revision, got groups=%+v", baseRep.Groups)
	}

	// Shift byte offsets in BOTH Box.java (above hashOf) AND BoxTest.java (above testSharedHash).
	prodV2 := `package demo;
// Inserted header comments to shift byte offset of hashOf.
public class Box {
    public int helper(int z) { return z + 1; }
    public static int hashOf(int x) { return x * 31; }
}
`
	testV2 := `package demo;
import static org.junit.jupiter.api.Assertions.assertEquals;
import org.junit.jupiter.api.Test;

public class BoxTest {
    @Test
    public void testAddedClean() {
        Box a = new Box();
        assertEquals(2, a.helper(1));
    }

    @Test
    public void testSharedHash() {
        assertEquals(Box.hashOf(1), Box.hashOf(1));
    }
}
`
	if err := os.WriteFile(filepath.Join(repo, "Box.java"), []byte(prodV2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "BoxTest.java"), []byte(testV2), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "Box.java", "BoxTest.java")
	runGit(t, repo, "commit", "-q", "-m", "shift both files")

	// Scan WITHOUT --direct (preserves dependency/file-only selection):
	chgRep, err := engine.Scan(bundledPlan, engine.Options{Base: baseSHA, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chgRep.Resolved) != 0 {
		t.Fatalf("line/byte shifts must NOT produce false Resolved entries, got %+v", chgRep.Resolved)
	}
	foundShifted := false
	for _, g := range chgRep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T605" {
				foundShifted = true
				if f.ID != baseID {
					t.Fatalf("T605 Finding.ID drifted across byte shift: base=%s after=%s", baseID, f.ID)
				}
				if chgRep.IsNewFinding(g, f.ID) {
					t.Fatalf("shifted pre-existing T605 finding must NOT be marked new")
				}
			}
		}
	}
	if !foundShifted {
		t.Fatalf("expected dependency-selected T605 in non-direct --changed scan")
	}

	var mdBuf bytes.Buffer
	if err := writeMarkdown(&mdBuf, chgRep, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	md := mdBuf.String()
	if strings.Contains(md, "### New findings") {
		t.Fatalf("shifted pre-existing finding must NOT appear under ### New findings:\n%s", md)
	}
	if !strings.Contains(md, "No new findings.") || !strings.Contains(md, "pre-existing finding(s) in untouched context omitted") {
		t.Fatalf("expected focused change summary omitting untouched context rows:\n%s", md)
	}

	// Scan WITH --direct: unchanged testSharedHash is excluded completely.
	dirRep, err := engine.Scan(bundledPlan, engine.Options{Base: baseSHA, Direct: true, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dirRep.Groups) != 0 || len(dirRep.Resolved) != 0 {
		t.Fatalf("--direct scan on clean addition + shifted test expected 0 groups/resolved, got groups=%d resolved=%d", len(dirRep.Groups), len(dirRep.Resolved))
	}

	// Distinct same-named declarations in ONE file must NOT collapse Finding.ID
	// when a test rebinds from Box.hashOf to OtherBox.hashOf.
	prodV3 := `package demo;
public class Box {
    public static int hashOf(int x) { return x * 31; }
}
class OtherBox {
    public static int hashOf(int x) { return x * 17; }
}
`
	testV3 := `package demo;
import static org.junit.jupiter.api.Assertions.assertEquals;
import org.junit.jupiter.api.Test;

public class BoxTest {
    @Test
    public void testSharedHash() {
        assertEquals(OtherBox.hashOf(1), OtherBox.hashOf(1));
    }
}
`
	if err := os.WriteFile(filepath.Join(repo, "Box.java"), []byte(prodV3), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "BoxTest.java"), []byte(testV3), 0o600); err != nil {
		t.Fatal(err)
	}
	reboundRep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	var reboundID string
	for _, g := range reboundRep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T605" {
				reboundID = f.ID
			}
		}
	}
	if reboundID == "" {
		t.Fatalf("expected T605 finding after rebinding to OtherBox.hashOf")
	}
	if reboundID == baseID {
		t.Fatalf("distinct same-named targets Box.hashOf and OtherBox.hashOf in one file MUST NOT share Finding.ID (%s)", baseID)
	}
}

// TestGateExcludesUnresolvedSI08AndPreservesLocalEvidence verifies that:
// an unresolved declaration (e.g. dynamic call alongside assert True) preserves its
// local cannot_fail finding in the report while NEVER failing --gate, whereas a
// resolved declaration with the same opted-in rule fails --gate with exit code 1.
func TestGateExcludesUnresolvedSI08AndPreservesLocalEvidence(t *testing.T) {
	rulesDir := t.TempDir()
	gatingRule := `schema: thinmint.rules/v1
rules:
- id: G405
  title: True constant
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: c
    where:
      call: [check.positive_constant, c]
  risk: Constant check cannot fail.
  advice: Replace with a real assertion.
  witness: source_span
`
	rulesPath := filepath.Join(rulesDir, "g405.yaml")
	if err := os.WriteFile(rulesPath, []byte(gatingRule), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rulesPath, false)
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	pyBase := `def test_unresolved_with_true():
    assert 1 == 1

def test_becomes_unresolved():
    x = 2
    assert x == 2
`
	if err := os.WriteFile(filepath.Join(repo, "test_si08.py"), []byte(pyBase), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "test_si08.py")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))

	// (1) Unresolved declaration with assert True (SI08) + newly unresolved edit:
	// preserves local G405 evidence in report, but --gate MUST pass (exit 0) and
	// SARIF level MUST be warning (not error).
	pyUnresolved := `def test_unresolved_with_true():
    eval("1")
    assert True

def test_becomes_unresolved():
    eval("2")
    assert True
`
	if err := os.WriteFile(filepath.Join(repo, "test_si08.py"), []byte(pyUnresolved), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "test_si08.py")
	runGit(t, repo, "commit", "-q", "-m", "unresolved with assert true")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(plan, engine.Options{Base: baseSHA, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Groups) == 0 {
		t.Fatalf("expected independent local G405 evidence to be preserved on unresolved declarations")
	}
	for _, g := range rep.Groups {
		if !g.Incomplete {
			t.Fatalf("expected %s to be marked Incomplete", g.Test)
		}
	}
	if got := rep.GateFindings(true); len(got) != 0 {
		t.Fatalf("unresolved declarations must NEVER fail --gate, got %+v", got)
	}
	if len(rep.NewlyUnresolved) == 0 {
		t.Fatalf("expected newly unresolved declaration to be recorded in NewlyUnresolved")
	}
	if err := run([]string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--gate", "--format", "sarif", "."}); err != nil {
		t.Fatalf("expected --gate exit 0 for unresolved declarations, got %v", err)
	}

	// (2) Resolved positive in existing file (both with and without --direct):
	// add a complete test with assert True -> --gate MUST fail (exit 1, count=1)!
	pyResolved := pyUnresolved + `
def test_resolved_positive():
    assert True
`
	if err := os.WriteFile(filepath.Join(repo, "test_si08.py"), []byte(pyResolved), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "test_si08.py")
	runGit(t, repo, "commit", "-q", "-m", "add resolved positive in existing file")

	for _, directFlag := range []bool{false, true} {
		args := []string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--gate", "--format", "markdown"}
		if directFlag {
			args = append(args, "--direct")
		}
		args = append(args, ".")
		err = run(args)
		var ge gateError
		if !errors.As(err, &ge) || ge.count != 1 {
			t.Fatalf("existing-file direct=%v: expected --gate exit 1 with count=1 for resolved positive only, got %v", directFlag, err)
		}
	}

	// (3) Resolved positive in a brand-new file (both with and without --direct):
	// adds a second gated finding -> count=2!
	if err := os.WriteFile(filepath.Join(repo, "test_new_file.py"), []byte("def test_brand_new():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "test_new_file.py")
	runGit(t, repo, "commit", "-q", "-m", "add resolved positive in new file")

	for _, directFlag := range []bool{false, true} {
		args := []string{"scan", "--rules-file", rulesPath, "--changed", baseSHA, "--gate", "--format", "sarif"}
		if directFlag {
			args = append(args, "--direct")
		}
		args = append(args, ".")
		err = run(args)
		var ge gateError
		if !errors.As(err, &ge) || ge.count != 2 {
			t.Fatalf("new-file direct=%v: expected --gate exit 1 with count=2, got %v", directFlag, err)
		}
	}

	// (4) Ambiguous pairing control: duplicate test names in a file -> AmbiguousBase=true -> NOT gated!
	ambigRepo := t.TempDir()
	if err := os.WriteFile(filepath.Join(ambigRepo, "test_dup.py"), []byte("def test_dup():\n    assert 1 == 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, ambigRepo, "init", "-q")
	runGit(t, ambigRepo, "add", "test_dup.py")
	runGit(t, ambigRepo, "commit", "-q", "-m", "base")
	ambigBase := strings.TrimSpace(runGit(t, ambigRepo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(ambigRepo, "test_dup.py"), []byte("def test_dup():\n    assert True\ndef test_dup():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, ambigRepo, "add", "test_dup.py")
	runGit(t, ambigRepo, "commit", "-q", "-m", "dup names")
	if err := os.Chdir(ambigRepo); err != nil {
		t.Fatal(err)
	}
	ambigRep, err := engine.Scan(plan, engine.Options{Base: ambigBase, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ambigRep.Groups) == 0 {
		t.Fatalf("expected findings in ambiguous-pairing control")
	}
	for _, g := range ambigRep.Groups {
		if !g.AmbiguousBase {
			t.Fatalf("expected AmbiguousBase=true for duplicate test name %s, got %+v", g.Test, g)
		}
	}
	if got := ambigRep.GateFindings(true); len(got) != 0 {
		t.Fatalf("ambiguous base pairing must NOT gate, got %+v", got)
	}
}

// TestMarkdownChangeAttributionAndLimit verifies that:
// (a) an edited test retaining an old finding alongside a new one separates
//
//	"### New findings" from "### Existing findings on edited declarations"
//	while --gate fails only on the new finding,
//
// (b) an ambiguous base pairing (AmbiguousBase) appears under
//
//	"### Findings with ambiguous base comparison" (never misattributed as
//	new or untouched context), and
//
// (c) an untouched sibling in the same file is counted as untouched context
//
//	and cannot consume --limit ahead of an edited declaration.
func TestMarkdownChangeAttributionAndLimit(t *testing.T) {
	rulesDir := t.TempDir()
	gatingRule := `schema: thinmint.rules/v1
rules:
- id: G405
  title: True constant
  scope: test
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: c
    where:
      call: [check.positive_constant, c]
  risk: Constant check cannot fail.
  advice: Replace with a real assertion.
  witness: source_span
`
	rulesPath := filepath.Join(rulesDir, "g405.yaml")
	if err := os.WriteFile(rulesPath, []byte(gatingRule), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rulesPath, false)
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	pyBase := `def helper():
    return 1

def test_untouched():
    _ = helper()
    assert True

def test_edited():
    assert True
`
	if err := os.WriteFile(filepath.Join(repo, "test_attr.py"), []byte(pyBase), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "test_attr.py")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))

	// (a) + (c): helper() changes so test_untouched is selected via file/dependency
	// context (NOT an edited declaration); test_edited retains its old assert True
	// AND adds a new constant tuple assertion.
	pyEdited := `def helper():
    return 2

def test_untouched():
    _ = helper()
    assert True

def test_edited():
    assert True
    assert (1 == 2, "new constant")
`
	if err := os.WriteFile(filepath.Join(repo, "test_attr.py"), []byte(pyEdited), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "test_attr.py")
	runGit(t, repo, "commit", "-q", "-m", "edit test_edited")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(plan, engine.Options{Base: baseSHA, Severity: "low", OrderByClaim: true})
	if err != nil {
		t.Fatal(err)
	}
	gatedList := rep.GateFindings(true)
	if len(gatedList) != 1 {
		t.Fatalf("expected exactly 1 newly introduced gated finding, got %d: %+v", len(gatedList), gatedList)
	}
	gatedMap := map[string]bool{gatedList[0].ID: true}
	var mdBuf bytes.Buffer
	if err := writeMarkdown(&mdBuf, rep, gatedMap, gatedList, true); err != nil {
		t.Fatal(err)
	}
	md := mdBuf.String()
	for _, want := range []string{
		"### Gate failures",
		"### New findings",
		"### Existing findings on edited declarations",
		"1 pre-existing finding(s) in untouched context omitted from change table",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected markdown to contain %q, got:\n%s", want, md)
		}
	}
	if strings.Contains(md, "test_untouched") {
		t.Fatalf("untouched sibling must not appear in change tables:\n%s", md)
	}

	// --limit 1 must retain test_edited (new finding) rather than test_untouched,
	// and gate verdict remains invariant (1 gated finding).
	limRep, err := engine.Scan(plan, engine.Options{Base: baseSHA, Severity: "low", OrderByClaim: true, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(limRep.Groups) != 1 || limRep.Groups[0].Test != "test_edited" {
		t.Fatalf("expected --limit 1 to prioritize edited test_edited, got %+v", limRep.Groups)
	}
	if got := limRep.GateFindings(true); len(got) != 1 {
		t.Fatalf("expected gate verdict invariant under --limit 1, got %+v", got)
	}

	// (b) Ambiguous pairing: duplicate test_dup must appear under
	// "### Findings with ambiguous base comparison", NOT new or untouched context.
	ambigRepo := t.TempDir()
	if err := os.WriteFile(filepath.Join(ambigRepo, "test_dup.py"), []byte("def test_dup():\n    assert 1 == 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, ambigRepo, "init", "-q")
	runGit(t, ambigRepo, "add", "test_dup.py")
	runGit(t, ambigRepo, "commit", "-q", "-m", "base")
	ambigBase := strings.TrimSpace(runGit(t, ambigRepo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(ambigRepo, "test_dup.py"), []byte("def test_dup():\n    assert True\ndef test_dup():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, ambigRepo, "add", "test_dup.py")
	runGit(t, ambigRepo, "commit", "-q", "-m", "dup")
	if err := os.Chdir(ambigRepo); err != nil {
		t.Fatal(err)
	}
	ambigRep, err := engine.Scan(plan, engine.Options{Base: ambigBase, Severity: "low", OrderByClaim: true})
	if err != nil {
		t.Fatal(err)
	}
	var ambigMD bytes.Buffer
	if err := writeMarkdown(&ambigMD, ambigRep, nil, nil, true); err != nil {
		t.Fatal(err)
	}
	amd := ambigMD.String()
	if !strings.Contains(amd, "### Findings with ambiguous base comparison") {
		t.Fatalf("expected ambiguous base section in markdown, got:\n%s", amd)
	}
	if strings.Contains(amd, "### New findings") || strings.Contains(amd, "untouched context") {
		t.Fatalf("ambiguous pairing must NOT be labeled new or untouched context:\n%s", amd)
	}
}

// TestTransferCollectionPurityAndMixedTypeControls verifies that:
// 1. A straight-line pure collection-returning function produces a validated T703 collection witness.
// 2. A conditional branched collection-returning function is conservatively withheld with explicit uncertainty.
// 3. A mixed-type branch (collection in one arm, text in the other) does NOT establish a collection witness.
// 4. A collection containing an unknown/effectful call element CANNOT grant a pure summary or ground sibling advice.
func TestTransferCollectionPurityAndMixedTypeControls(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	prodPy := `def pure_straight(n):
    return [n, n + 1]

def pure_branch(n):
    if n > 0:
        return [1, 2]
    return [3, 4]

def mixed_branch(n):
    if n > 0:
        return [1, 2]
    return "ab"

def impure_collection(n):
    if n > 0:
        return [1, external_effect(n)]
    return [3, 4]
`
	testPy := `from prod import pure_straight, pure_branch, mixed_branch, impure_collection

def test_pure_straight_size_only():
    x = pure_straight(1)
    assert len(x) == 2

def test_pure_branch_size_only():
    x = pure_branch(1)
    assert len(x) == 2

def test_mixed_branch_size_only():
    x = mixed_branch(1)
    assert len(x) == 2

def test_impure_sibling_exact():
    assert impure_collection(1) == [1, 2]

def test_impure_collection_size_only():
    x = impure_collection(1)
    assert len(x) == 2
`
	if err := os.WriteFile(filepath.Join(repo, "prod.py"), []byte(prodPy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "test_summary_ctrl.py"), []byte(testPy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "prod.py", "test_summary_ctrl.py")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	byTest := map[string][]engine.Finding{}
	for _, g := range rep.Groups {
		byTest[g.Test] = append(byTest[g.Test], g.Findings...)
	}

	// 1. Positive: straight-line pure_straight produces a validated T703 collection witness.
	foundPure := false
	for _, f := range byTest["test_pure_straight_size_only"] {
		if f.Rule.ID != "T703" {
			continue
		}
		var items []*int
		if f.Witness == nil || !f.Witness.Validated || json.Unmarshal([]byte(f.Witness.ValidatedValue), &items) != nil || len(items) != 2 {
			t.Fatalf("need a validated pair of numbers, got %+v", f.Witness)
		}
		if items[0] == nil || items[1] == nil || *items[0] == 1 && *items[1] == 2 {
			t.Fatalf("expected two integers different from the observed pair, got %s", f.Witness.ValidatedValue)
		}
		foundPure = true
	}
	if !foundPure {
		t.Fatalf("expected validated T703 collection witness on pure_straight, got %+v", byTest["test_pure_straight_size_only"])
	}

	// 2. Conditional pure branch: conservatively withheld with explicit uncertainty (not a silent clear).
	for _, f := range byTest["test_pure_branch_size_only"] {
		if f.Rule.ID == "T703" {
			t.Fatalf("branched return must be withheld rather than claiming a T703 witness, got %+v", f)
		}
	}
	branchExplain, err := engine.ExplainRule(bundledPlan, engine.Options{}, "T703", "test_summary_ctrl.py::test_pure_branch_size_only")
	if err != nil {
		t.Fatalf("ExplainRule(T703, pure_branch): %v", err)
	}
	if len(branchExplain.Bindings) == 0 || !slices.ContainsFunc(branchExplain.Bindings, func(b engine.WhyNotBinding) bool {
		return !b.Emitted && (b.Truth == query.Unknown || b.WithheldReason != "")
	}) {
		t.Fatalf("expected T703 withheld/uncertain explanation on branched pure_branch, got bindings=%+v", branchExplain.Bindings)
	}

	// 3. Control: mixed_branch (list vs str) MUST NOT establish a T703 collection witness.
	for _, f := range byTest["test_mixed_branch_size_only"] {
		if f.Rule.ID == "T703" {
			t.Fatalf("mixed-type branch must NOT establish a T703 collection witness, got %+v", f)
		}
	}

	// 4. Control: impure_collection ([1, external_effect(n)]) MUST NOT grant a pure summary
	// or sibling-grounded recommended_check.
	for _, f := range byTest["test_impure_collection_size_only"] {
		if f.RecommendedCheck != "" || (f.Witness != nil && f.Witness.GroundSite != "") {
			t.Fatalf("impure collection element must NOT grant a pure summary or sibling grounding, got %+v", f)
		}
		if f.Rule.ID == "T703" {
			t.Fatalf("impure collection element must NOT produce a pure collection T703 witness, got %+v", f)
		}
	}
}

// TestEndToEndJSHoistedLocalFunctionShadowAbstains verifies that
// a JS local function declaration shadows an imported helper even when called
// BEFORE its declaration (hoisted), as well as after it, so it must NEVER ground
// a sibling recommendation from the imported helper.
func TestEndToEndJSHoistedLocalFunctionShadowAbstains(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)
	repo := t.TempDir()
	cartJS := `export function totals(c) {
  return ["a", "b"];
}
`
	testJS := `import { test, expect } from "vitest";
import { totals } from "./cart.js";

test("sibling exact", () => {
  expect(totals(1)).toEqual(["a", "b"]);
});

test("positive imported totals", () => {
  const got = totals(1);
  expect(got).toHaveLength(2);
});

test("hoisted local shadow before declaration", () => {
  const got = totals(1);
  expect(got).toHaveLength(2);
  function totals(c) {
    return ["x", "y"];
  }
});

test("local shadow after declaration", () => {
  function totals(c) {
    return ["x", "y"];
  }
  const got = totals(1);
  expect(got).toHaveLength(2);
});
`
	if err := os.WriteFile(filepath.Join(repo, "cart.js"), []byte(cartJS), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cart.test.js"), []byte(testJS), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "cart.js", "cart.test.js")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	rep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	positiveGrounded := false
	for _, g := range rep.Groups {
		switch g.Test {
		case "positive imported totals":
			for _, f := range g.Findings {
				if f.RecommendedCheck != "" && f.Witness != nil && f.Witness.GroundSite != "" {
					positiveGrounded = true
				}
			}
		case "hoisted local shadow before declaration", "local shadow after declaration":
			for _, f := range g.Findings {
				if f.RecommendedCheck != "" || (f.Witness != nil && f.Witness.GroundSite != "") {
					t.Fatalf("JS local function shadow (%s) must NEVER ground sibling recommendation from imported totals: %+v", g.Test, f)
				}
			}
		}
	}
	if !positiveGrounded {
		if _, isWaiting := language.WaitingFor("totals.test.js"); isWaiting {
			if len(rep.Groups) != 0 || !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool { return strings.Contains(w, "not supported yet") }) {
				t.Fatalf("waiting JS surface expected 0 groups and 'not supported yet' warning, got groups=%d warnings=%v", len(rep.Groups), rep.Run.Warnings)
			}
			return
		}
		t.Fatalf("expected positive imported totals test to ground a sibling recommendation (non-vacuous control); groups=%+v", rep.Groups)
	}
}
