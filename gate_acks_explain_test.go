package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// built is the program as the tests run it. It is the same for all of them, so it
// is built when the first asks for it.
var built struct {
	once sync.Once
	dir  string
	err  error
}

func TestMain(m *testing.M) {
	// Sanitize inherited GIT_* variables and disable host global/system Git
	// config once before any test starts (including parallel tests). Individual
	// tests may still inject decoy GIT_* values via t.Setenv to verify local
	// isolation boundaries.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")
	emptyXDG, _ := os.MkdirTemp("", "thinmint-root-xdg-")
	if emptyXDG != "" {
		_ = os.Setenv("XDG_CONFIG_HOME", emptyXDG)
	}

	code := m.Run()
	if emptyXDG != "" {
		_ = os.RemoveAll(emptyXDG)
	}
	if built.dir != "" {
		if err := os.RemoveAll(built.dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	os.Exit(code)
}

func buildThinmintBinary(t *testing.T) string {
	t.Helper()
	built.once.Do(func() {
		if built.dir, built.err = os.MkdirTemp("", "thinmint-test-"); built.err != nil {
			return
		}
		if out, err := exec.Command("go", "build", "-o", filepath.Join(built.dir, "thinmint"), ".").CombinedOutput(); err != nil {
			built.err = fmt.Errorf("%w\n%s", err, out)
		}
	})
	if built.err != nil {
		t.Fatalf("go build thinmint binary: %v", built.err)
	}
	return filepath.Join(built.dir, "thinmint")
}

func runBinary(t *testing.T, bin, dir string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = testgit.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stdout.String(), stderr.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), stdout.String(), stderr.String()
	}
	t.Fatalf("exec %v: %v", args, err)
	return -1, "", ""
}

func TestBinaryGateExitCodesAndDisplayFilterInvariance(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	rulesYAML := `schema: thinmint.rules/v1
rules:
  - id: G_MED
    title: Medium gated constant assertion
    severity: medium
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion never fails.
    advice: Replace constant assertion with a behavioral check.
  - id: G_HIGH_NONGATED
    title: High non-gated production call
    severity: high
    claim: cannot_fail
    gate: false
    scope: test
    select:
      from: test.operations
      as: op
      where:
        fact: [production, op]
    witness: source_span
    risk: Production call in scope.
    advice: Check real output.
`
	rulesDir := t.TempDir()
	rulesPath := filepath.Join(rulesDir, "gate_rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "quiet_dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "quiet_dir", "README.md"), []byte("quiet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "calc.py"), []byte("def total(x):\n    return x + 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "test_base.py"), []byte("from calc import total\n\ndef test_advisory():\n    total(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")
	baseSHA := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))

	// A directory needs supported source, even when the surrounding tree has tests.
	if code, _, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "quiet_dir"); code != 2 {
		t.Fatalf("directory without source should exit 2, got %d stderr=%s", code, stderr)
	}
	if err := os.WriteFile(filepath.Join(repo, "quiet_dir", "lib.py"), []byte("size = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "quiet_dir/lib.py")
	if code, _, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "quiet_dir"); code != 0 {
		t.Fatalf("valid quiet_dir should exit 0, got %d stderr=%s", code, stderr)
	}
	if code, _, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "nosuch_dir"); code != 2 {
		t.Fatalf("missing path nosuch_dir should exit 2, got %d", code)
	}
	if code, _, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--changed", "nonexistent-rev"); code != 2 {
		t.Fatalf("invalid base rev should exit 2, got %d", code)
	}
	if code, _, _ := runBinary(t, bin, repo, "scan", "--gate", "--no-such-flag"); code != 2 {
		t.Fatalf("unknown flag should exit 2, got %d", code)
	}

	// Add two tests with assert True so --limit 1 hides one and --severity high hides G_MED.
	if err := os.WriteFile(filepath.Join(repo, "test_gate.py"), []byte(
		"def test_first():\n    assert True\n\ndef test_second():\n    assert True\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "test_gate.py")
	runGit(t, repo, "commit", "-q", "-m", "add gated tests")

	// Extract actual G_MED finding IDs via JSON scan.
	code, jsonOut, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--format", "json")
	if code != 0 {
		t.Fatalf("advisory json scan should exit 0, got %d stderr=%s", code, stderr)
	}
	var rep engine.Report
	if err := json.Unmarshal([]byte(jsonOut), &rep); err != nil {
		t.Fatalf("unmarshal json report: %v", err)
	}
	var medIDs []string
	var advisory int
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			switch f.Rule.ID {
			case "G_HIGH_NONGATED":
				advisory++
			case "G_MED":
				medIDs = append(medIDs, f.ID)
			}
		}
	}
	if advisory != 1 {
		t.Fatalf("expected one non-gating finding, got %d", advisory)
	}
	if len(medIDs) != 2 {
		t.Fatalf("expected 2 G_MED findings, got %d (%v)", len(medIDs), medIDs)
	}

	// Gate fails (exit 1) across all formats.
	for _, fmtName := range []string{"text", "json", "sarif", "markdown"} {
		if code, _, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--format", fmtName); code != 1 {
			t.Fatalf("format=%s expected exit 1, got %d stderr=%s", fmtName, code, stderr)
		}
	}

	// Display filters (--severity high, --rule G_HIGH_NONGATED, --limit 1) must NEVER suppress gating,
	// and hidden blockers must be explained in text and markdown.
	code, textOut, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--severity", "high", "--format", "text")
	if code != 1 {
		t.Fatalf("--severity high must NOT suppress medium gate blocker, got exit %d", code)
	}
	if !strings.Contains(textOut, "Gate blockers hidden by display filters") || !strings.Contains(textOut, "G_MED") {
		t.Fatalf("expected text output to explain hidden G_MED gate blocker, got:\n%s", textOut)
	}

	code, mdOut, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--rule", "G_HIGH_NONGATED", "--format", "markdown")
	if code != 1 {
		t.Fatalf("--rule G_HIGH_NONGATED must NOT suppress G_MED gate blocker, got exit %d", code)
	}
	if !strings.Contains(mdOut, "### Gate failures") || !strings.Contains(mdOut, "G_MED") {
		t.Fatalf("expected markdown output to explain hidden G_MED gate blocker, got:\n%s", mdOut)
	}

	if code, _, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--limit", "1", "--format", "text"); code != 1 {
		t.Fatalf("--limit 1 must NOT suppress gate blocker, got exit %d", code)
	}

	// Machine formats (json and sarif) keep stdout valid and filtered while surfacing
	// hidden blocker IDs and locations on stderr.
	for _, fmtName := range []string{"json", "sarif"} {
		code, stdout, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--severity", "high", "--format", fmtName)
		if code != 1 {
			t.Fatalf("format=%s --severity high expected exit 1, got %d stderr=%s", fmtName, code, stderr)
		}
		var parsed any
		if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
			t.Fatalf("format=%s stdout must remain valid JSON, got err=%v stdout=%s", fmtName, err, stdout)
		}
		if !strings.Contains(stderr, "gate blocker(s) hidden by display filters") ||
			!strings.Contains(stderr, "test_gate.py:") ||
			!strings.Contains(stderr, medIDs[0]) || !strings.Contains(stderr, medIDs[1]) {
			t.Fatalf("format=%s stderr must list hidden blocker IDs (%v) and locations, got:\n%s", fmtName, medIDs, stderr)
		}
	}

	// Mixed valid + invalid --rule selection must fail with exit 2.
	if code, _, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--rule", "G_MED", "--rule", "NO_SUCH_RULE"); code != 2 || !strings.Contains(stderr, "unknown rule") {
		t.Fatalf("mixed valid+invalid --rule should exit 2 with unknown rule, got code=%d stderr=%s", code, stderr)
	}

	// --changed baseSHA sees new gated findings -> exit 1; --changed HEAD (no changes) -> exit 0.
	if code, _, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--changed", baseSHA); code != 1 {
		t.Fatalf("--changed baseSHA expected exit 1, got %d", code)
	}
	if code, _, _ := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--changed", "HEAD"); code != 0 {
		t.Fatalf("--changed HEAD with no new findings expected exit 0, got %d", code)
	}

	// Acknowledging both G_MED findings leaves only the non-gating finding.
	ackPath := filepath.Join(rulesDir, "acks.yaml")
	ackYAML := "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + medIDs[0] + "\n    reason: accepted 1\n  - id: " + medIDs[1] + "\n    reason: accepted 2\n"
	if err := os.WriteFile(ackPath, []byte(ackYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--acknowledged", ackPath); code != 0 {
		t.Fatalf("fully acknowledged gate should exit 0, got %d stderr=%s", code, stderr)
	}
}

func TestIncompleteDeclarationWithholdsAdviceAndGateAcrossFormats(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	const ruleAdvice = "UNIQUE_ADVICE_SENTINEL_FOR_INCOMPLETE_CHECK"
	rulesYAML := `schema: thinmint.rules/v1
rules:
  - id: G_INC
    title: Constant assertion
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion never fails.
    advice: "` + ruleAdvice + `"
`
	rulesPath := filepath.Join(t.TempDir(), "inc_rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	// Unresolved helper call makes the declaration incomplete while assert True remains a proved local finding.
	testPy := "def test_partial_with_local_const():\n    unknown_helper()\n    assert True\n"
	if err := os.WriteFile(filepath.Join(repo, "test_partial.py"), []byte(testPy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "test_partial.py")
	runGit(t, repo, "commit", "-q", "-m", "init")

	// Must exit 0 under --gate across all formats, keep finding visible, and withhold advice + fallback advice.
	for _, fmtName := range []string{"text", "json", "sarif", "markdown"} {
		code, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--gate", "--format", fmtName)
		if code != 0 {
			t.Fatalf("format=%s: incomplete declaration must NOT fail --gate, got exit %d stderr=%s", fmtName, code, stderr)
		}
		if !strings.Contains(out, "G_INC") {
			t.Fatalf("format=%s: expected local G_INC finding to stay visible, got:\n%s", fmtName, out)
		}
		if fmtName == "sarif" {
			// In SARIF, driver.rules[].help carries static rule catalog metadata,
			// while results[].message and results[].properties must NOT render advice for incomplete declarations.
			var doc struct {
				Runs []struct {
					Results []struct {
						Message    struct{ Text string } `json:"message"`
						Level      string                `json:"level"`
						Properties map[string]any        `json:"properties"`
					} `json:"results"`
				} `json:"runs"`
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatalf("unmarshal sarif: %v", err)
			}
			if len(doc.Runs) != 1 || len(doc.Runs[0].Results) != 1 {
				t.Fatalf("expected 1 SARIF result, got %+v", doc)
			}
			res := doc.Runs[0].Results[0]
			if res.Level == "error" {
				t.Fatalf("incomplete declaration must not have SARIF gate level error")
			}
			if strings.Contains(res.Message.Text, ruleAdvice) {
				t.Fatalf("SARIF result message must withhold fallback advice for incomplete declaration, got %q", res.Message.Text)
			}
			if _, ok := res.Properties["recommendation"]; ok {
				t.Fatalf("SARIF result properties must omit recommendation for incomplete declaration")
			}
			continue
		}
		if fmtName == "json" {
			var rep engine.Report
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("unmarshal json: %v", err)
			}
			if len(rep.Groups) != 1 || !rep.Groups[0].Incomplete || len(rep.Groups[0].Findings) != 1 {
				t.Fatalf("expected 1 incomplete group with 1 finding, got %+v", rep.Groups)
			}
			f := rep.Groups[0].Findings[0]
			if f.Recommendation != "" || f.RecommendedCheck != "" {
				t.Fatalf("JSON finding must withhold Recommendation and RecommendedCheck on incomplete declaration, got %+v", f)
			}
			continue
		}
		if strings.Contains(out, ruleAdvice) || strings.Contains(out, "advice:") {
			t.Fatalf("format=%s: must withhold rendered and fallback advice for incomplete declaration, got:\n%s", fmtName, out)
		}
	}
}

func TestAcknowledgementsCoverageAndBasePathNormalization(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)

	rulesYAML := `schema: thinmint.rules/v1
rules:
  - id: ACK_HIGH
    title: High constant assertion
    severity: high
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion.
    advice: Check behavior.
  - id: ACK_MED
    title: Medium constant assertion
    severity: medium
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion.
    advice: Check behavior.
`
	rulesPath := filepath.Join(t.TempDir(), "ack_rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "test_a.py"), []byte("def test_a():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "sub", "test_b.py"), []byte("def test_b():\n    assert 1 + 1 == 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-q", "-m", "base")

	// Find exact ID of test_a finding.
	code, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--format", "json")
	if code != 0 {
		t.Fatalf("scan failed: %d %s", code, stderr)
	}
	var baseRep engine.Report
	if err := json.Unmarshal([]byte(out), &baseRep); err != nil {
		t.Fatal(err)
	}
	if len(baseRep.Groups) != 1 || len(baseRep.Groups[0].Findings) != 2 {
		t.Fatalf("expected 1 mixed group with 2 findings (ACK_HIGH + ACK_MED), got %+v", baseRep.Groups)
	}
	var highID, medID string
	for _, f := range baseRep.Groups[0].Findings {
		switch f.Rule.ID {
		case "ACK_HIGH":
			highID = f.ID
		case "ACK_MED":
			medID = f.ID
		}
	}
	if highID == "" || medID == "" {
		t.Fatalf("expected both ACK_HIGH and ACK_MED findings, got %+v", baseRep.Groups[0].Findings)
	}
	liveID := medID

	// 0. Mixed group where the higher-severity finding (ACK_HIGH) is acknowledged:
	//    group severity MUST recompute to "medium" even on the default (--severity low) path,
	//    and the group must drop under --severity high.
	ackHighOnly := filepath.Join(t.TempDir(), "ack_high.yaml")
	if err := os.WriteFile(ackHighOnly, []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: "+highID+"\n    reason: accepted high\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--acknowledged", ackHighOnly, "--format", "json")
	if code != 0 {
		t.Fatalf("default scan with ackHighOnly failed: %d %s", code, stderr)
	}
	var mixedRep engine.Report
	if err := json.Unmarshal([]byte(out), &mixedRep); err != nil {
		t.Fatal(err)
	}
	if len(mixedRep.Groups) != 1 || mixedRep.Groups[0].Severity != "medium" {
		t.Fatalf("acknowledging high finding in mixed group must recompute group severity to medium on default path, got %+v", mixedRep.Groups)
	}
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--severity", "high", "--acknowledged", ackHighOnly, "--format", "json")
	if code != 0 {
		t.Fatalf("high-severity scan with ackHighOnly failed: %d %s", code, stderr)
	}
	var mixedHighRep engine.Report
	if err := json.Unmarshal([]byte(out), &mixedHighRep); err != nil {
		t.Fatal(err)
	}
	if len(mixedHighRep.Groups) != 0 {
		t.Fatalf("mixed group with high finding acknowledged must not appear under --severity high, got %+v", mixedHighRep.Groups)
	}

	// Commit in-tree ack file with liveID at base.
	inTreeAck := filepath.Join(repo, "acks.yaml")
	if err := os.WriteFile(inTreeAck, []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: "+liveID+"\n    reason: existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "acks.yaml")
	runGit(t, repo, "commit", "-q", "-m", "add base acks")
	baseWithAck := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))

	// Now update in-tree acks.yaml to add a stale/nonexistent ID "stale-id-123".
	if err := os.WriteFile(inTreeAck, []byte(
		"schema: thinmint.ack/v1\nacknowledged:\n  - id: "+liveID+"\n    reason: existing\n  - id: stale-id-123\n    reason: newly added\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Full scan with --severity high: liveID is medium (hidden by display filter),
	//    yet MUST NOT be marked stale; stale-id-123 IS marked stale (complete scan coverage).
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--severity", "high", "--acknowledged", inTreeAck, "--format", "json")
	if code != 0 {
		t.Fatalf("scan failed: %d %s", code, stderr)
	}
	var fullRep engine.Report
	if err := json.Unmarshal([]byte(out), &fullRep); err != nil {
		t.Fatal(err)
	}
	if len(fullRep.StaleAcknowledgements) != 1 || fullRep.StaleAcknowledgements[0].ID != "stale-id-123" {
		t.Fatalf("expected only stale-id-123 to be stale under --severity high, got %+v", fullRep.StaleAcknowledgements)
	}

	// The same tracked configuration is inert inside the tree. Naming it as
	// a second scan target leaves that request uncovered.
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--severity", "high", "--acknowledged", inTreeAck, "--format", "json", ".", "acks.yaml")
	if code != 0 {
		t.Fatalf("advisory scan failed: %d %s", code, stderr)
	}
	mixed := decodeGateReport(t, out)
	if mixed.Run.Tests != fullRep.Run.Tests || len(mixed.Run.UnanalyzedPaths) != 1 || mixed.Run.UnanalyzedPaths[0].Path != "acks.yaml" || len(mixed.StaleAcknowledgements) != 0 {
		t.Fatalf("coverage of explicitly named policy: %+v stale=%+v", mixed.Run, mixed.StaleAcknowledgements)
	}

	// 2. Partial scope (sub/test_b.py only) MUST withhold stale status completely.
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--acknowledged", inTreeAck, "--format", "json", "sub/test_b.py")
	if code != 0 {
		t.Fatalf("partial path scan failed: %d %s", code, stderr)
	}
	var partialRep engine.Report
	if err := json.Unmarshal([]byte(out), &partialRep); err != nil {
		t.Fatal(err)
	}
	if len(partialRep.StaleAcknowledgements) != 0 {
		t.Fatalf("partial path scan must withhold stale acknowledgements, got %+v", partialRep.StaleAcknowledgements)
	}

	// 3. Absolute in-tree --acknowledged path with --changed baseWithAck normalizes to repo-relative path:
	//    only stale-id-123 is reported as added (NOT liveID which existed at base), and stale is withheld under --changed.
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--changed", baseWithAck, "--acknowledged", inTreeAck, "--format", "json")
	if code != 0 {
		t.Fatalf("changed scan with abs in-tree ack failed: %d %s", code, stderr)
	}
	var absRep engine.Report
	if err := json.Unmarshal([]byte(out), &absRep); err != nil {
		t.Fatal(err)
	}
	if len(absRep.StaleAcknowledgements) != 0 {
		t.Fatalf("--changed scan must withhold stale acknowledgements, got %+v", absRep.StaleAcknowledgements)
	}
	if len(absRep.AddedAcknowledgements) != 1 || absRep.AddedAcknowledgements[0].ID != "stale-id-123" {
		t.Fatalf("absolute in-tree ack path must normalize for base comparison (only stale-id-123 added), got %+v", absRep.AddedAcknowledgements)
	}

	// 4. External export --acknowledged path (outside checkout) has NO implied revision history:
	//    AddedAcknowledgements must be empty!
	extAck := filepath.Join(t.TempDir(), "external-acks.yaml")
	if err := os.WriteFile(extAck, []byte("schema: thinmint.ack/v1\nacknowledged:\n  - id: "+liveID+"\n    reason: trusted export\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = runBinary(t, bin, repo, "scan", "--rules-file", rulesPath, "--changed", baseWithAck, "--acknowledged", extAck, "--format", "json")
	if code != 0 {
		t.Fatalf("changed scan with external ack failed: %d %s", code, stderr)
	}
	var extRep engine.Report
	if err := json.Unmarshal([]byte(out), &extRep); err != nil {
		t.Fatal(err)
	}
	if len(extRep.AddedAcknowledgements) != 0 {
		t.Fatalf("external export ack file must NOT infer AddedAcknowledgements, got %+v", extRep.AddedAcknowledgements)
	}
}

func TestRulesTestWB05CLIValidationAndPerSurfacePairs(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := t.TempDir()

	// 1. Unmatched --rule ID (including mixed valid + invalid selections) must fail (exit 2), NEVER silently pass 0/0.
	for _, args := range [][]string{
		{"rules", "--rule", "T999", "test"},
		{"rules", "test", "--rule", "T999"},
		{"rules", "--rule", "T405", "--rule", "T999", "test"},
		{"rules", "test", "--rule", "T405", "--rule", "T999"},
	} {
		code, stdout, stderr := runBinary(t, bin, dir, args...)
		if code != 2 {
			t.Fatalf("args=%v expected exit 2 for unknown rule, got %d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		if !strings.Contains(stderr, "unknown rule") {
			t.Fatalf("args=%v expected unknown rule error, got stderr=%s", args, stderr)
		}
	}

	// 2. Explicit local pack with a complete Python pair passes (does NOT require all 12 adapters).
	validPack := filepath.Join(dir, "py_only.yaml")
	validYAML := `schema: thinmint.rules/v1
rules:
  - id: LOCAL_PY
    title: Local Python constant check
    severity: medium
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion.
    advice: Check behavior.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          test_a.py: |
            def test_a():
                assert True
      - name: py_clear
        surface: py
        expect: clear
        files:
          test_a.py: |
            def test_a():
                assert 1 + 1 == 2
`
	if err := os.WriteFile(validPack, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runBinary(t, bin, dir, "rules", "test", validPack); code != 0 {
		t.Fatalf("valid Python-only pack should pass, got exit %d stdout=%s stderr=%s", code, stdout, stderr)
	}

	// 3. Explicit local pack with py match + go clear (no surface has a complete pair) MUST fail.
	brokenPack := filepath.Join(dir, "split_surfaces.yaml")
	brokenYAML := `schema: thinmint.rules/v1
rules:
  - id: LOCAL_SPLIT
    title: Split surface examples
    severity: medium
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion.
    advice: Check behavior.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          test_a.py: |
            def test_a():
                assert True
      - name: go_clear
        surface: go
        expect: clear
        files:
          a_test.go: |
            package a
            import "testing"
            func TestA(t *testing.T) {
                if 1+1 != 2 { t.Fatal("bad") }
            }
`
	if err := os.WriteFile(brokenPack, []byte(brokenYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"rules", "test", brokenPack},
		{"rules", "--rules-file", brokenPack, "test"},
	} {
		code, stdout, stderr := runBinary(t, bin, dir, args...)
		if code != 2 {
			t.Fatalf("args=%v split-surface pack must fail with exit 2, got %d stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		if !strings.Contains(stderr, "missing_surface") {
			t.Fatalf("args=%v expected missing_surface failure, got stderr=%s", args, stderr)
		}
	}

	// 4. Explicit local pack with py match+clear AND an unknown-only go surface MUST fail with missing_surface on go.
	unknownOnlyPack := filepath.Join(dir, "unknown_only_surface.yaml")
	unknownOnlyYAML := `schema: thinmint.rules/v1
rules:
  - id: LOCAL_UNKNOWN_SURF
    title: Unknown-only surface control
    severity: low
    claim: admits
    scope: test
    select:
      from: test.constraints
      as: link
      where:
        all:
          - fact: [production, link.operation]
          - not:
              fact: [error_result, link.result]
          - call: [observation.strongest_weak, link.operation]
    witness: observation_trace
    risk: Shape only.
    advice: Check the content.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          prod.py: |
            def compute(x):
                return "ok"
          test_shape.py: |
            from prod import compute
            def test_only_presence():
                val = compute(1)
                assert val is not None
      - name: py_clear
        surface: py
        expect: clear
        files:
          prod.py: |
            def compute(x):
                return "ok"
          test_shape.py: |
            from prod import compute
            def test_checks_exact():
                val = compute(1)
                assert val == "ok"
      - name: go_unknown_only
        surface: go
        expect: unknown
        files:
          prod.go: |
            package p
            func compute(x int) string { return "ok" }
          shape_test.go: |
            package p
            import "testing"
            func TestUnresolvedHelper(t *testing.T) {
                got := compute(1)
                if len(got) != 2 {
                    t.Fatal("bad len")
                }
                verifyHelper(t, got)
            }
`
	if err := os.WriteFile(unknownOnlyPack, []byte(unknownOnlyYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runBinary(t, bin, dir, "rules", "test", unknownOnlyPack)
	if code != 2 {
		t.Fatalf("unknown-only go surface pack must fail with exit 2, got %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "missing_surface") || !strings.Contains(stderr, "(go)") {
		t.Fatalf("expected missing_surface on go for unknown-only surface, got stderr=%s", stderr)
	}
}

func TestExplainRuleWB04SharedContextAndWitnessEligibility(t *testing.T) {
	bundledPlan := bundledPlanForTests(t)

	repo := t.TempDir()
	// prod.py holds a resolved production helper returning a list so T703's
	// predicate evaluates True on weak cardinality checks, while contradictory
	// length checks in test_withheld force replay to withhold the admits finding.
	// test_explain.py also keeps a test-local helper in test_unknown to contrast
	// True-but-withheld against non-True bindings.
	prodPy := `def fetch() -> list[int]:
    return [1, 2]
`
	testPy := `from prod import fetch

def local_fetch():
    return external()

def test_pos():
    assert True

def test_withheld():
    res = fetch()
    assert len(res) == 2
    assert len(res) == 3

def test_unknown():
    res = local_fetch()
    assert len(res) == 2
`
	if err := os.WriteFile(filepath.Join(repo, "prod.py"), []byte(prodPy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "test_explain.py"), []byte(testPy), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "prod.py", "test_explain.py")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	testgit.IsolateProcess(t)

	scanRep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	var posFindingID string
	for _, g := range scanRep.Groups {
		if g.Test == "test_pos" {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" {
					posFindingID = f.ID
				}
			}
		}
		if g.Test == "test_withheld" || g.Test == "test_unknown" {
			for _, f := range g.Findings {
				if f.Rule.ID == "T703" {
					t.Fatalf("expected scan to withhold T703 on %s, got %+v", g.Test, f)
				}
			}
		}
	}
	if posFindingID == "" {
		t.Fatalf("expected T405 finding on test_pos")
	}

	// 1. ExplainRule on test_pos returns Emitted=true and exact FindingID matching scan.
	posExplain, err := engine.ExplainRule(bundledPlan, engine.Options{}, "T405", "test_explain.py::test_pos")
	if err != nil {
		t.Fatal(err)
	}
	foundExactID := false
	for _, b := range posExplain.Bindings {
		if b.Truth == query.True && b.Emitted && b.FindingID == posFindingID {
			foundExactID = true
		}
	}
	if !foundExactID {
		t.Fatalf("expected ExplainRule to emit exact scan FindingID %s, got %+v", posFindingID, posExplain.Bindings)
	}

	// 2. ExplainRule on test_withheld for T703 must produce an actual True
	// binding that is withheld (Emitted=false, empty FindingID, non-empty WithheldReason).
	withheldExplain, err := engine.ExplainRule(bundledPlan, engine.Options{}, "T703", "test_explain.py::test_withheld")
	if err != nil {
		t.Fatal(err)
	}
	var textBuf bytes.Buffer
	if err := writeWhyNot(&textBuf, withheldExplain); err != nil {
		t.Fatalf("writeWhyNot: %v", err)
	}
	lines := strings.Split(textBuf.String(), "\n")
	sawTrueWithheld := false
	for _, b := range withheldExplain.Bindings {
		if b.Truth == query.True {
			if b.Emitted || b.FindingID != "" {
				t.Fatalf("ExplainRule claimed emitted finding on test_withheld where scan emitted none: %+v", b)
			}
			if b.WithheldReason == "" {
				t.Fatalf("ExplainRule must explain why a True predicate produced no finding: %+v", b)
			}
			prefix := "  " + b.SubjectID + " ("
			reason := terminal(b.WithheldReason)
			paired := false
			for _, line := range lines {
				if strings.HasPrefix(line, prefix) && strings.Contains(line, reason) {
					paired = true
					break
				}
			}
			if !paired {
				t.Fatalf("writeWhyNot must pair subject %q with its own withheld reason %q on the same binding line, got:\n%s", b.SubjectID, reason, textBuf.String())
			}
			sawTrueWithheld = true
		}
	}
	if !sawTrueWithheld {
		t.Fatalf("expected at least one True-but-withheld binding for test_withheld, got %+v", withheldExplain.Bindings)
	}

	// 3. Control: test-local helper in test_unknown is not a production call, so
	// T703 must have no True binding (distinguishing unknown/false from true-but-withheld).
	unknownExplain, err := engine.ExplainRule(bundledPlan, engine.Options{}, "T703", "test_explain.py::test_unknown")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range unknownExplain.Bindings {
		if b.Truth == query.True {
			t.Fatalf("expected no True binding for test-local helper in test_unknown, got %+v", b)
		}
	}
}

func TestExplainRuleWB04MatchLimitBoundAgreesWithScan(t *testing.T) {
	rulesYAML := `schema: thinmint.rules/v1
rules:
  - id: BOUND_CONST
    title: Constant assertion bound test
    severity: medium
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        call: [check.positive_constant, item]
    witness: source_span
    risk: Constant assertion.
    advice: Replace with a real check.
`
	rulesPath := filepath.Join(t.TempDir(), "bound_rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(rulesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rulesPath, false)
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	var sb strings.Builder
	sb.WriteString("def test_many_constants():\n")
	for range 35 {
		sb.WriteString("    assert True\n")
	}
	if err := os.WriteFile(filepath.Join(repo, "test_bound.py"), []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "add", "test_bound.py")
	runGit(t, repo, "commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	testgit.IsolateProcess(t)

	scanRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	scanIDs := map[string]bool{}
	for _, g := range scanRep.Groups {
		for _, f := range g.Findings {
			scanIDs[f.ID] = true
		}
	}
	if len(scanIDs) != 32 {
		t.Fatalf("expected scan to emit 32 bounded findings for 35 checks, got %d", len(scanIDs))
	}

	exp, err := engine.ExplainRule(plan, engine.Options{}, "BOUND_CONST", "test_bound.py::test_many_constants")
	if err != nil {
		t.Fatal(err)
	}
	if len(exp.Bindings) != 35 {
		t.Fatalf("expected ExplainRule to preserve all 35 trace bindings, got %d", len(exp.Bindings))
	}
	emittedIDs := map[string]bool{}
	omittedByLimit := 0
	for _, b := range exp.Bindings {
		if b.Truth != query.True {
			t.Fatalf("expected all 35 bindings to evaluate True, got %+v", b)
		}
		if b.Emitted {
			if !scanIDs[b.FindingID] {
				t.Fatalf("ExplainRule emitted FindingID %q not present in scan output", b.FindingID)
			}
			emittedIDs[b.FindingID] = true
		} else {
			if b.FindingID != "" {
				t.Fatalf("non-emitted binding must have empty FindingID, got %+v", b)
			}
			if !strings.Contains(b.WithheldReason, "match limit") {
				t.Fatalf("expected match limit withheld reason on binding beyond 32, got %+v", b)
			}
			omittedByLimit++
		}
	}
	if len(emittedIDs) != 32 || omittedByLimit != 3 {
		t.Fatalf("expected 32 emitted IDs matching scan and 3 match-limit withheld bindings, got emitted=%d omitted=%d", len(emittedIDs), omittedByLimit)
	}
}

func TestGateAcksBinaryAndDirectReaderGitIsolation(t *testing.T) {
	bin := buildThinmintBinary(t)
	bundledPlan := bundledPlanForTests(t)

	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "test_target.py"), []byte("def test_const():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, target, "init", "-q")
	runGit(t, target, "add", "test_target.py")
	runGit(t, target, "commit", "-q", "-m", "init")

	decoy := t.TempDir()
	if err := os.WriteFile(filepath.Join(decoy, "test_decoy_only.py"), []byte("def test_decoy():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, decoy, "init", "-q")
	runGit(t, decoy, "add", "test_decoy_only.py")
	runGit(t, decoy, "commit", "-q", "-m", "decoy")
	decoyBefore := testgit.SnapshotRepo(t, decoy)

	poisonHome := t.TempDir()
	poisonCfg := filepath.Join(poisonHome, ".gitconfig")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(target); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	testgit.IsolateProcess(t)
	ctrlRep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil || len(ctrlRep.Groups) != 1 || len(ctrlRep.Groups[0].Findings) == 0 {
		t.Fatalf("clean control expected T405 finding on target, err=%v groups=%+v", err, ctrlRep)
	}
	wantID := ctrlRep.Groups[0].Findings[0].ID

	// Config-only comparison: establish a successful raw reader on the clean
	// synthetic HOME first (with GIT_CONFIG_NOSYSTEM=1 and isolated XDG), then
	// add the malformed global config file to that identical HOME and distinguish
	// actual Git exit failure from launch errors before verifying runBinary.
	t.Run("malformed_home_config_only", func(t *testing.T) {
		for _, kv := range os.Environ() {
			k, _, ok := strings.Cut(kv, "=")
			if ok && strings.HasPrefix(k, "GIT_") {
				t.Setenv(k, "")
				_ = os.Unsetenv(k)
			}
		}
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		t.Setenv("HOME", poisonHome)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(poisonHome, ".config"))

		cleanRaw := exec.Command(bin, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
		cleanRaw.Dir = target
		cleanOut, err := cleanRaw.Output()
		if err != nil {
			t.Fatalf("clean synthetic HOME raw binary failed before poisoning: %v", err)
		}
		var cleanRawRep engine.Report
		if err := json.Unmarshal(cleanOut, &cleanRawRep); err != nil {
			t.Fatalf("parse clean raw JSON: %v\n%s", err, cleanOut)
		}
		if len(cleanRawRep.Groups) != 1 || cleanRawRep.Groups[0].Declaration.Path != "test_target.py" || len(cleanRawRep.Groups[0].Findings) == 0 || cleanRawRep.Groups[0].Findings[0].Rule.ID != "T405" || cleanRawRep.Groups[0].Findings[0].ID != wantID {
			t.Fatalf("clean raw binary got groups=%+v, want test_target.py T405 %q", cleanRawRep.Groups, wantID)
		}

		if err := os.WriteFile(poisonCfg, []byte("[core\n\tbroken =\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		poisonRaw := exec.Command(bin, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
		poisonRaw.Dir = target
		out, err := poisonRaw.CombinedOutput()
		var exitErr *exec.ExitError
		if err == nil || !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("unisolated binary under malformed synthetic HOME/.gitconfig: err=%v exit=%v out=%s, want exit 2", err, exitErr, out)
		}

		code, stdout, stderr := runBinary(t, bin, target, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
		if code != 0 {
			t.Fatalf("runBinary under malformed HOME exited %d: stderr=%s", code, stderr)
		}
		var cfgRep engine.Report
		if err := json.Unmarshal([]byte(stdout), &cfgRep); err != nil {
			t.Fatalf("parse runBinary JSON under malformed HOME: %v\n%s", err, stdout)
		}
		if len(cfgRep.Groups) != 1 || cfgRep.Groups[0].Declaration.Path != "test_target.py" || cfgRep.Groups[0].Test != "test_const" || len(cfgRep.Groups[0].Findings) == 0 || cfgRep.Groups[0].Findings[0].Rule.ID != "T405" || cfgRep.Groups[0].Findings[0].ID != wantID {
			t.Fatalf("runBinary under malformed HOME got groups=%+v, want test_target.py::test_const T405 %q", cfgRep.Groups, wantID)
		}
	})

	// Index-only control: compare tracked files and valid JSON scan output under
	// a clean index vs GIT_INDEX_FILE pointing at the distinct decoy inventory,
	// failing on any unexpected error, then verify isolated readers.
	t.Run("index_only_sensitivity_and_isolation", func(t *testing.T) {
		for _, kv := range os.Environ() {
			k, _, ok := strings.Cut(kv, "=")
			if ok && strings.HasPrefix(k, "GIT_") {
				t.Setenv(k, "")
				_ = os.Unsetenv(k)
			}
		}
		cleanHome := t.TempDir()
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		t.Setenv("HOME", cleanHome)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(cleanHome, ".config"))

		cleanLS := exec.Command("git", "ls-files")
		cleanLS.Dir = target
		cleanLSOut, err := cleanLS.Output()
		if err != nil {
			t.Fatalf("clean git ls-files failed: %v", err)
		}
		if got := strings.TrimSpace(string(cleanLSOut)); got != "test_target.py" {
			t.Fatalf("clean git ls-files = %q, want %q", got, "test_target.py")
		}

		t.Setenv("GIT_INDEX_FILE", filepath.Join(decoy, ".git", "index"))

		decoyLS := exec.Command("git", "ls-files")
		decoyLS.Dir = target
		decoyLSOut, err := decoyLS.Output()
		if err != nil {
			t.Fatalf("overridden git ls-files failed: %v", err)
		}
		if got := strings.TrimSpace(string(decoyLSOut)); got != "test_decoy_only.py" {
			t.Fatalf("overridden git ls-files = %q, want %q", got, "test_decoy_only.py")
		}

		rawIdxCmd := exec.Command(bin, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
		rawIdxCmd.Dir = target
		rawIdxOut, rawIdxErr := rawIdxCmd.Output()
		if rawIdxErr != nil {
			t.Fatalf("raw binary under decoy GIT_INDEX_FILE failed unexpectedly: %v\n%s", rawIdxErr, rawIdxOut)
		}
		var rawIdxRep engine.Report
		if err := json.Unmarshal(rawIdxOut, &rawIdxRep); err != nil {
			t.Fatalf("parse raw binary JSON under decoy GIT_INDEX_FILE: %v\n%s", err, rawIdxOut)
		}
		if len(rawIdxRep.Groups) != 0 {
			t.Fatalf("raw binary under decoy GIT_INDEX_FILE got groups=%+v, want empty non-target scan", rawIdxRep.Groups)
		}

		code, stdout, stderr := runBinary(t, bin, target, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
		if code != 0 {
			t.Fatalf("runBinary under index-only override exited %d: stderr=%s", code, stderr)
		}
		var idxRep engine.Report
		if err := json.Unmarshal([]byte(stdout), &idxRep); err != nil {
			t.Fatalf("parse runBinary JSON under index-only override: %v\n%s", err, stdout)
		}
		if len(idxRep.Groups) != 1 || idxRep.Groups[0].Declaration.Path != "test_target.py" || idxRep.Groups[0].Test != "test_const" || len(idxRep.Groups[0].Findings) == 0 || idxRep.Groups[0].Findings[0].Rule.ID != "T405" || idxRep.Groups[0].Findings[0].ID != wantID {
			t.Fatalf("runBinary under index-only override got groups=%+v, want test_target.py::test_const T405 %q", idxRep.Groups, wantID)
		}
		idIdxRep := newIdentityRepo(t, map[string]string{"test_target.py": "def test_const():\n    assert True\n"}).scan(engine.Options{})
		if len(idIdxRep.Groups) != 1 || idIdxRep.Groups[0].Declaration.Path != "test_target.py" || idIdxRep.Groups[0].Test != "test_const" || len(idIdxRep.Groups[0].Findings) != 1 || idIdxRep.Groups[0].Findings[0].Rule.ID != "GCONST" || idIdxRep.Groups[0].Findings[0].ID == "" {
			t.Fatalf("newIdentityRepo under index-only override got groups=%+v, want test_target.py::test_const GCONST finding", idIdxRep.Groups)
		}
		if decoyAfter := testgit.SnapshotRepo(t, decoy); !reflect.DeepEqual(decoyBefore, decoyAfter) {
			t.Fatalf("decoy scratch repo mutated during index-only subtest:\nbefore: %+v\nafter:  %+v", decoyBefore, decoyAfter)
		}
	})

	// Full decoy repository overrides plus malformed global config.
	t.Setenv("HOME", poisonHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(poisonHome, ".config"))
	t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
	t.Setenv("GIT_WORK_TREE", decoy)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(decoy, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(decoy, ".git", "objects"))
	t.Setenv("GIT_CONFIG_GLOBAL", poisonCfg)

	// Subprocess binary uses testgit.Env() (per-command isolation without process mutation).
	code, stdout, stderr := runBinary(t, bin, target, "scan", "--format", "json", "--severity", "low", "--rule", "T405")
	if code != 0 {
		t.Fatalf("runBinary under decoy env exited %d: stderr=%s", code, stderr)
	}
	var binRep engine.Report
	if err := json.Unmarshal([]byte(stdout), &binRep); err != nil {
		t.Fatalf("parse runBinary JSON: %v\n%s", err, stdout)
	}
	if len(binRep.Groups) != 1 || binRep.Groups[0].Test != "test_const" || len(binRep.Groups[0].Findings) == 0 || binRep.Groups[0].Findings[0].ID != wantID {
		t.Fatalf("runBinary under decoy env got groups=%+v, want test_const finding %q", binRep.Groups, wantID)
	}

	// Direct in-process readers stay isolated after testgit.IsolateProcess.
	testgit.IsolateProcess(t)
	dirRep, err := engine.Scan(bundledPlan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil || len(dirRep.Groups) != 1 || dirRep.Groups[0].Test != "test_const" || len(dirRep.Groups[0].Findings) == 0 || dirRep.Groups[0].Findings[0].ID != wantID {
		t.Fatalf("direct Scan after IsolateProcess got err=%v groups=%+v, want test_const finding %q", err, dirRep, wantID)
	}
	exp, err := engine.ExplainRule(bundledPlan, engine.Options{}, "T405", "test_target.py::test_const")
	if err != nil || len(exp.Bindings) == 0 || exp.Bindings[0].FindingID != wantID {
		t.Fatalf("direct ExplainRule after IsolateProcess got err=%v bindings=%+v, want finding %q", err, exp, wantID)
	}

	// newIdentityRepo direct reader isolates process Git env under decoy overrides.
	t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
	t.Setenv("GIT_WORK_TREE", decoy)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(decoy, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(decoy, ".git", "objects"))
	idRep := newIdentityRepo(t, map[string]string{"test_target.py": "def test_const():\n    assert True\n"}).scan(engine.Options{})
	if len(idRep.Groups) != 1 || idRep.Groups[0].Test != "test_const" || len(idRep.Groups[0].Findings) == 0 {
		t.Fatalf("newIdentityRepo under decoy env got groups=%+v, want test_const finding", idRep.Groups)
	}

	decoyAfter := testgit.SnapshotRepo(t, decoy)
	if !reflect.DeepEqual(decoyBefore, decoyAfter) {
		t.Fatalf("decoy scratch repo mutated:\nbefore: %+v\nafter:  %+v", decoyBefore, decoyAfter)
	}
}
