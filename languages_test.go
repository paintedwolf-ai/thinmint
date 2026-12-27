package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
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

func TestSurfaceStatesAbsentUnresolvedUsable(t *testing.T) {
	plan := bundledPlanForTests(t)
	const absent = "test_usable.unregistered"
	const source = "def test_const():\n    assert True\n"
	files := map[string]string{
		"test_usable.py": source,
		"sample_spec.rb": "RSpec.describe 'sum' do\n  it('adds') { expect(1 + 2).to eq(3) }\nend\n",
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

	// Unresolved/waiting surface (rb): reported as not supported yet, 0 findings.
	waitRep, err := engine.Scan(plan, engine.Options{Paths: []string{"sample_spec.rb"}, Severity: "low"})
	if err != nil {
		t.Fatalf("waiting scan failed: %v", err)
	}
	if len(waitRep.Groups) != 0 {
		t.Fatalf("expected 0 groups on waiting surface sample_spec.rb, got %d", len(waitRep.Groups))
	}
	if u := waitRep.Run.Unsupported; len(u) != 1 || u[0].Language != "rb" || u[0].Files != 1 || u[0].Reason == "" {
		t.Fatalf("expected one unsupported Ruby file with a reason, got %+v", u)
	}
	if len(waitRep.Run.Warnings) == 0 || len(waitRep.Run.UnanalyzedPaths) != 1 || waitRep.Run.UnanalyzedPaths[0].Path != "sample_spec.rb" {
		t.Fatalf("expected a warning for the named unsupported path, got %+v", waitRep.Run)
	}

	if _, ok := language.ForPath(absent); ok {
		t.Fatalf("unexpected language for %s", absent)
	}
	absentRep, err := engine.Scan(plan, engine.Options{Paths: []string{absent}, Severity: "low"})
	if err != nil {
		t.Fatalf("absent surface scan failed: %v", err)
	}
	if len(absentRep.Groups) != 0 || len(absentRep.Run.Unsupported) != 0 || !slices.Equal(absentRep.Run.SelectionNotices.WithoutTests, []string{absent}) {
		t.Fatalf("expected %s to have no tests, got %+v", absent, absentRep.Run)
	}
}

func requireUnsupportedSurfaces(t *testing.T, got []engine.UnsupportedFiles, wantLangs ...string) {
	t.Helper()
	gotMap := map[string]engine.UnsupportedFiles{}
	for _, u := range got {
		if u.Language == "" || u.Reason == "" || u.Files <= 0 {
			t.Errorf("incomplete unsupported surface record: %+v", u)
		}
		gotMap[u.Language] = u
	}
	for _, lang := range wantLangs {
		if _, ok := gotMap[lang]; !ok {
			t.Errorf("missing unsupported surface %q in %+v", lang, got)
		}
	}
	if len(gotMap) != len(wantLangs) {
		t.Errorf("unsupported surfaces = %+v, want exact languages %v", got, wantLangs)
	}
}
