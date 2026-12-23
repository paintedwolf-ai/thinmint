package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

var bundledSupport = sync.OnceValues(func() (*engine.Support, error) {
	plan, err := compile("", false)
	if err != nil {
		return nil, err
	}
	return engine.MeasureSupport(plan, nil)
})

func measuredSupport(t *testing.T) *engine.Support {
	t.Helper()
	s, err := bundledSupport()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Every language that a bundled example names must be registered, so that a
// missing entry cannot drop one from the table without notice.
func TestExampleLanguagesAreRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, l := range measuredSupport(t).Languages {
		registered[l.Name] = true
	}
	missing := map[string]bool{}
	for _, r := range bundledPlanForTests(t).Rules {
		for _, ex := range r.Examples {
			if !registered[ex.Surface] && !missing[ex.Surface] {
				missing[ex.Surface] = true
				t.Errorf("examples use the language %q, which is neither supported nor listed as unsupported", ex.Surface)
			}
		}
	}
}

func TestAnalysisDocSupportCurrent(t *testing.T) {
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
	want := measuredSupport(t).Markdown()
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
	textOut, err := captureStdout(t, func() error { return run([]string{"languages"}) })
	if err != nil {
		t.Fatalf("languages text failed: %v", err)
	}
	if textOut != measuredSupport(t).Text() {
		t.Errorf("languages text output mismatch")
	}

	mdOut, err := captureStdout(t, func() error { return run([]string{"languages", "--format", "markdown"}) })
	if err != nil {
		t.Fatalf("languages markdown failed: %v", err)
	}
	if mdOut != measuredSupport(t).Markdown() {
		t.Errorf("languages markdown output mismatch")
	}

	// A custom table appears in the output for its bound surface.
	tables := t.TempDir()
	table := "framework: soup\nsurfaces: [py]\nbind:\n- import: soup\nnames:\n  shout: {effect: output, operands: [{message: {rest: 0}}]}\n"
	for _, dir := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(tables, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tables, "checks", "soup.yaml"), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	customOut, err := captureStdout(t, func() error { return run([]string{"languages", "--frameworks-file", tables}) })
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
