package main

import (
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func TestAnalysisDocCapabilityMatrixCurrent(t *testing.T) {
	raw, err := os.ReadFile("docs/analysis.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	const (
		begin = "<!-- BEGIN GENERATED: thinmint languages --format markdown -->\n"
		end   = "<!-- END GENERATED: thinmint languages --format markdown -->"
	)
	start := strings.Index(doc, begin)
	if start < 0 {
		t.Fatalf("docs/analysis.md missing start marker %q", strings.TrimSpace(begin))
	}
	rest := doc[start+len(begin):]
	stop := strings.Index(rest, end)
	if stop < 0 {
		t.Fatalf("docs/analysis.md missing end marker %q", end)
	}
	got := rest[:stop]
	plan := bundledPlanForTests(t)
	support, err := engine.MeasureSupport(plan, frameworks.Builtin())
	if err != nil {
		t.Fatalf("engine.MeasureSupport failed: %v", err)
	}
	want := support.Markdown()
	if got != want {
		t.Fatalf("docs/analysis.md supported-surfaces table is stale; regenerate with `thinmint languages --format markdown`\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	r.Close()
	return buf.String(), runErr
}

func TestLanguagesCommand(t *testing.T) {
	plan := bundledPlanForTests(t)
	support, err := engine.MeasureSupport(plan, frameworks.Builtin())
	if err != nil {
		t.Fatalf("engine.MeasureSupport failed: %v", err)
	}

	textOut, err := captureStdout(t, func() error { return run([]string{"languages"}) })
	if err != nil {
		t.Fatalf("languages text failed: %v", err)
	}
	if textOut != support.Text() {
		t.Errorf("languages text output mismatch")
	}

	mdOut, err := captureStdout(t, func() error { return run([]string{"languages", "--format", "markdown"}) })
	if err != nil {
		t.Fatalf("languages markdown failed: %v", err)
	}
	if mdOut != support.Markdown() {
		t.Errorf("languages markdown output mismatch")
	}

	// Custom frameworks file appears in the output for its bound surface.
	tablePath := filepath.Join(t.TempDir(), "soup.yaml")
	table := "framework: soup\nsurfaces: [py]\nbind:\n  - import: soup\nnames:\n  assertSoup: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}\n"
	if err := os.WriteFile(tablePath, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	customOut, err := captureStdout(t, func() error { return run([]string{"languages", "--frameworks-file", tablePath}) })
	if err != nil {
		t.Fatalf("languages with --frameworks-file failed: %v", err)
	}
	if !strings.Contains(customOut, "soup") {
		t.Errorf("languages with --frameworks-file did not include custom framework: %s", customOut)
	}

	if err := run([]string{"languages", "--format", "json"}); err == nil {
		t.Errorf("languages --format json succeeded, want error")
	}
}

func TestScanRequiresRegisteredSurface(t *testing.T) {
	plan := bundledPlanForTests(t)
	const absent = "test_usable.unregistered"
	const source = "def test_const():\n    assert True\n"
	files := map[string]string{
		"test_usable.py": source,
		absent:           source,
	}
	initFactTestRepo(t, files)

	// Usable surface (py): analyzed and emits T405.
	usableRep, err := engine.Scan(plan, engine.Options{Paths: []string{"test_usable.py"}, Severity: "low"})
	if err != nil {
		t.Fatalf("usable scan failed: %v", err)
	}
	if len(usableRep.Groups) == 0 {
		t.Fatalf("expected finding on usable surface test_usable.py, got 0 groups")
	}

	if _, ok := language.ForPath(absent); ok {
		t.Fatalf("unexpected language for %s", absent)
	}
	absentRep, err := engine.Scan(plan, engine.Options{Paths: []string{absent}, Severity: "low"})
	if err != nil {
		t.Fatalf("absent surface scan failed: %v", err)
	}
	if len(absentRep.Groups) != 0 || len(absentRep.Run.UnanalyzedPaths) != 1 || absentRep.Run.UnanalyzedPaths[0].Path != absent || len(absentRep.Run.SelectionNotices.WithoutTests) != 0 {
		t.Fatalf("expected %s to be unanalyzed, got %+v", absent, absentRep.Run)
	}
}

func requireAnalyzedSurfaces(t *testing.T, got map[string]int, names ...string) {
	t.Helper()
	for _, name := range names {
		if got[name] == 0 {
			t.Errorf("no tests analyzed for %s, got %v", name, got)
		}
	}
}

// requireSingleChecks verifies discovery separately from rule matches. A
// missing check would otherwise make its negative example pass for free.
func requireSingleChecks(t *testing.T, r *engine.Report, counts map[string]int) {
	t.Helper()
	total := 0
	for _, n := range counts {
		total += n
	}
	if !maps.Equal(r.Run.Languages, counts) || r.Run.Tests != total || len(r.Diagnostics) != total {
		t.Fatalf("discovered %v (%d tests and %d diagnostics), want %v", r.Run.Languages, r.Run.Tests, len(r.Diagnostics), counts)
	}
	for _, d := range r.Diagnostics {
		if d.Skipped || d.Checks != 1 {
			t.Errorf("%s %s: skipped=%t, checks=%d", d.Language, d.Test, d.Skipped, d.Checks)
		}
	}
}
