package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/parity"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func writeReportFile(t *testing.T, dir, name string, rep *engine.Report) string {
	t.Helper()
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func validReport(version string, ids ...string) *engine.Report {
	var findings []engine.Finding
	for _, id := range ids {
		findings = append(findings, engine.Finding{
			ID:      id,
			Rule:    query.Rule{ID: "T621", Severity: "medium", Claim: "cannot_fail"},
			Span:    graph.Span{Path: "a_test.go", Line: 10},
			Witness: &engine.Witness{Type: "feasible_path", Value: "empty", Assumptions: "none"},
		})
	}
	groups := []*engine.Group{}
	after := map[string]int{}
	if len(findings) > 0 {
		groups = append(groups, &engine.Group{
			Test:        "TestA",
			Language:    "go",
			Severity:    "medium",
			Declaration: graph.Span{Path: "a_test.go", Line: 10},
			Findings:    findings,
		})
		after["medium"] = 1
	}
	return &engine.Report{
		Run: engine.Run{
			Schema:          parity.ExpectedSchema,
			Version:         version,
			OperatorVersion: "1",
			Source:          "src-1",
			Catalog:         "cat-1",
			Frameworks:      "fw-1",
			Files:           1,
			Tests:           1,
			Languages:       map[string]int{"go": 1},
			Before:          map[string]int{},
			After:           after,
			Request:         &engine.Request{Paths: []string{}, Severity: "low", Rules: []string{}},
			UnanalyzedPaths: []engine.Unanalyzed{},
		},
		Groups: groups,
		DiagnosticsSummary: &engine.Breakdown{
			Affected: []engine.Diagnostic{},
		},
	}
}

func TestCLIExitCodesAndFormats(t *testing.T) {
	dir := t.TempDir()
	base := writeReportFile(t, dir, "base.json", validReport("v1", "id-1"))
	same := writeReportFile(t, dir, "same.json", validReport("v2", "id-1"))
	diffRep := validReport("v2", "id-1", "id-2")
	diffRep.Groups[0].Findings[0].Witness.Assumptions = "changed assumption"
	diff := writeReportFile(t, dir, "diff.json", diffRep)

	partialRep := validReport("v1", "id-1")
	partialRep.Run.Truncated = 1
	partialRep.Run.Warnings = []string{"flag_groups_test.go:164: tuple budget exhausted"}
	partial1 := writeReportFile(t, dir, "partial1.json", partialRep)
	partial2 := writeReportFile(t, dir, "partial2.json", partialRep)

	truncRep := validReport("v2")
	truncRep.Run.Truncated = 3
	trunc := writeReportFile(t, dir, "trunc.json", truncRep)

	emptyObj := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyObj, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Complete parity -> exit 0.
	var out, errBuf bytes.Buffer
	if code := run([]string{"--repo", "demo", base, same}, &out, &errBuf); code != 0 {
		t.Fatalf("parity exit = %d, want 0\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "status: COMPLETE PARITY") || !strings.Contains(out.String(), "version=v1") || !strings.Contains(out.String(), "version=v2") {
		t.Fatalf("unexpected parity text output:\n%s", out.String())
	}

	// Partial parity (identical limitations) -> exit 0, visibly PARTIAL PARITY.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--repo", "demo-partial", partial1, partial2}, &out, &errBuf); code != 0 {
		t.Fatalf("partial parity exit = %d, want 0\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "status: PARTIAL PARITY") || !strings.Contains(out.String(), "limitation:") {
		t.Fatalf("expected PARTIAL PARITY and limitation lines:\n%s", out.String())
	}

	// Added + changed finding -> exit 1 + JSON output with sampled.changed populated.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--format", "json", "--sample", "2", base, diff}, &out, &errBuf); code != 1 {
		t.Fatalf("diff exit = %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	var parsed jsonOutput
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal json output: %v\n%s", err, out.String())
	}
	if parsed.Status != "diff" || parsed.Empty || len(parsed.Diff.Added) != 1 || len(parsed.Diff.Changed) != 1 {
		t.Fatalf("unexpected json diff: %+v", parsed)
	}
	if parsed.Sampled == nil || len(parsed.Sampled.Added) != 1 || len(parsed.Sampled.Changed) != 1 {
		t.Fatalf("expected sampled added and changed entries, got %+v", parsed.Sampled)
	}

	// Degraded truncated scan -> exit 2 (incomplete).
	out.Reset()
	errBuf.Reset()
	if code := run([]string{base, trunc}, &out, &errBuf); code != 2 {
		t.Fatalf("truncated exit = %d, want 2\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "INCOMPLETE SCAN") {
		t.Fatalf("expected INCOMPLETE SCAN in output:\n%s", out.String())
	}

	// Empty JSON object -> exit 2.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{base, emptyObj}, &out, &errBuf); code != 2 {
		t.Fatalf("empty object exit = %d, want 2\nstderr: %s", code, errBuf.String())
	}

	// Claim-only change -> exit 1 and text output prints the claim change (not equal pairs).
	claimRep := validReport("v2", "id-1")
	claimRep.Groups[0].Findings[0].Rule.Claim = "admits"
	claimDiff := writeReportFile(t, dir, "claim.json", claimRep)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{base, claimDiff}, &out, &errBuf); code != 1 {
		t.Fatalf("claim diff exit = %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), `claim "cannot_fail"->"admits"`) {
		t.Fatalf("expected claim change in text output:\n%s", out.String())
	}
	if strings.Contains(out.String(), "severity medium->medium") {
		t.Fatalf("expected unchanged fields not to be printed as equal pairs:\n%s", out.String())
	}

	// Gate-only and GroupIncomplete-only changes -> exit 1 and print exact differing field.
	gateRep := validReport("v2", "id-1")
	gateRep.Groups[0].Findings[0].Rule.Gate = true
	gateDiff := writeReportFile(t, dir, "gate.json", gateRep)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{base, gateDiff}, &out, &errBuf); code != 1 {
		t.Fatalf("gate diff exit = %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "gate false->true") {
		t.Fatalf("expected gate change in text output:\n%s", out.String())
	}

	incRep := validReport("v2", "id-1")
	incRep.Groups[0].Incomplete = true
	incDiff := writeReportFile(t, dir, "inc.json", incRep)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{base, incDiff}, &out, &errBuf); code != 1 {
		t.Fatalf("group_incomplete diff exit = %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "group_incomplete false->true") {
		t.Fatalf("expected group_incomplete change in text output:\n%s", out.String())
	}

	// Failed stdout write in text mode -> exit 2 with error on stderr.
	errBuf.Reset()
	if code := run([]string{base, same}, failingWriter{}, &errBuf); code != 2 || errBuf.Len() == 0 {
		t.Fatalf("failing writer exit = %d, stderr=%q, want 2 with error", code, errBuf.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }
