package main

import (
	"bytes"
	"encoding/json"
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
			Witness: &engine.Witness{Type: "feasible_path", Value: "empty"},
		})
	}
	return &engine.Report{
		Run: engine.Run{
			Schema:  parity.ExpectedSchema,
			Version: version,
			Catalog: "cat-1",
			Source:  "src-1",
			Files:   1,
			Tests:   1,
		},
		Groups: []*engine.Group{{
			Test:        "TestA",
			Language:    "go",
			Declaration: graph.Span{Path: "a_test.go", Line: 10},
			Findings:    findings,
		}},
	}
}

func TestCLIExitCodesAndFormats(t *testing.T) {
	dir := t.TempDir()
	base := writeReportFile(t, dir, "base.json", validReport("v1", "id-1"))
	same := writeReportFile(t, dir, "same.json", validReport("v2", "id-1"))
	diff := writeReportFile(t, dir, "diff.json", validReport("v2", "id-1", "id-2"))

	truncRep := validReport("v2")
	truncRep.Run.Truncated = 3
	trunc := writeReportFile(t, dir, "trunc.json", truncRep)

	emptyObj := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyObj, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Parity -> exit 0.
	var out, errBuf bytes.Buffer
	if code := run([]string{"--repo", "demo", base, same}, &out, &errBuf); code != 0 {
		t.Fatalf("parity exit = %d, want 0\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "status: PARITY") || !strings.Contains(out.String(), "version=v1") || !strings.Contains(out.String(), "version=v2") {
		t.Fatalf("unexpected parity text output:\n%s", out.String())
	}

	// Added finding -> exit 1 + JSON output.
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--format", "json", "--sample", "2", base, diff}, &out, &errBuf); code != 1 {
		t.Fatalf("diff exit = %d, want 1\nstdout: %s\nstderr: %s", code, out.String(), errBuf.String())
	}
	var parsed jsonOutput
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal json output: %v\n%s", err, out.String())
	}
	if parsed.Empty || len(parsed.Diff.Added) != 1 || parsed.Diff.Added[0].ID != "id-2" {
		t.Fatalf("unexpected json diff: %+v", parsed)
	}

	// Truncated scan -> exit 2 (incomplete).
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
}
