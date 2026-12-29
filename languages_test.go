package main

import (
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Measuring support runs every bundled example. Tests only read this result.
var bundledSupport struct {
	once   sync.Once
	report *engine.Support
	err    error
}

func bundledSupportForTests(t *testing.T) *engine.Support {
	t.Helper()
	plan := bundledPlanForTests(t)
	bundledSupport.once.Do(func() {
		bundledSupport.report, bundledSupport.err = engine.MeasureSupport(plan, frameworks.Builtin())
	})
	if bundledSupport.err != nil {
		t.Fatal(bundledSupport.err)
	}
	return bundledSupport.report
}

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
	support := bundledSupportForTests(t)
	want := support.Markdown()
	if got != want {
		t.Fatalf("docs/analysis.md supported-surfaces table is stale; regenerate with `thinmint languages --format markdown`\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestCapabilityMatrixCoversRegisteredSurfaces(t *testing.T) {
	plan := bundledPlanForTests(t)
	support := bundledSupportForTests(t)
	registered := language.Surfaces()
	if len(support.Languages) != len(registered) {
		t.Fatalf("MeasureSupport returned %d languages, want %d registered surfaces", len(support.Languages), len(registered))
	}
	byName := make(map[string]engine.LanguageSupport, len(support.Languages))
	for _, l := range support.Languages {
		if _, dup := byName[l.Name]; dup {
			t.Fatalf("duplicate surface %q in MeasureSupport", l.Name)
		}
		byName[l.Name] = l
	}

	planRuleIDs := make(map[string]bool, len(plan.Rules))
	for _, r := range plan.Rules {
		planRuleIDs[r.ID] = true
	}
	if len(support.Rules) != len(planRuleIDs) {
		t.Fatalf("MeasureSupport returned %d rules, want %d bundled rules", len(support.Rules), len(planRuleIDs))
	}
	seenRules := make(map[string]bool, len(support.Rules))
	for _, r := range support.Rules {
		if !planRuleIDs[r.ID] {
			t.Errorf("unexpected rule %q in MeasureSupport", r.ID)
		}
		if seenRules[r.ID] {
			t.Errorf("duplicate rule %q in MeasureSupport", r.ID)
		}
		seenRules[r.ID] = true
	}
	for id := range planRuleIDs {
		if !seenRules[id] {
			t.Errorf("bundled rule %q missing from MeasureSupport", id)
		}
	}

	for _, s := range registered {
		l, ok := byName[s.Name]
		if !ok {
			t.Errorf("registered surface %q missing from MeasureSupport", s.Name)
			continue
		}
		if l.DisplayName == "" || l.DisplayName != s.DisplayName {
			t.Errorf("surface %q DisplayName = %q, want %q", s.Name, l.DisplayName, s.DisplayName)
		}
		if len(l.Extensions) == 0 || !slices.Equal(l.Extensions, s.Extensions) {
			t.Errorf("surface %q Extensions = %v, want %v", s.Name, l.Extensions, s.Extensions)
		}
		if len(l.Frameworks) == 0 {
			t.Errorf("surface %q has no bound frameworks in MeasureSupport", s.Name)
		}
		working := 0
		for _, r := range support.Rules {
			reason, excluded := r.Reasons[s.Name]
			if !excluded {
				working++
			} else if reason == "" {
				t.Errorf("surface %q rule %s has empty exclusion reason", s.Name, r.ID)
			}
		}
		if working == 0 {
			t.Errorf("surface %q has 0 working rules in MeasureSupport", s.Name)
		}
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
	t.Parallel()
	support := bundledSupportForTests(t)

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
