package parity

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func makeReport(line int, ids ...string) *engine.Report {
	var findings []engine.Finding
	for _, id := range ids {
		findings = append(findings, engine.Finding{
			ID:      id,
			Rule:    query.Rule{ID: "T621", Severity: "medium", Claim: "cannot_fail"},
			Span:    graph.Span{Path: "a_test.go", Line: line},
			Witness: &engine.Witness{Type: "feasible_path", Value: "empty"},
		})
	}
	return &engine.Report{
		Run: engine.Run{
			Schema:  ExpectedSchema,
			Version: "test-rev",
			Catalog: "cat-digest",
			Source:  "src-digest",
			Files:   1,
			Tests:   1,
		},
		Groups: []*engine.Group{{
			Test:        "TestA",
			Language:    "go",
			Declaration: graph.Span{Path: "a_test.go", Line: line},
			Findings:    findings,
		}},
	}
}

func scanRealFixture(t *testing.T, files map[string]string, ruleSources []query.Source) (*engine.Report, []byte) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	if len(ruleSources) == 0 {
		for _, sub := range []string{"predicates", "rules"} {
			loaded, err := query.Load(filepath.Join(root, sub))
			if err != nil {
				t.Fatalf("load %s: %v", sub, err)
			}
			ruleSources = append(ruleSources, loaded...)
		}
	}
	plan, err := query.Compile(ruleSources, engine.Registry())
	if err != nil {
		t.Fatalf("compile rules: %v", err)
	}
	fw, err := frameworks.Load("")
	if err != nil {
		t.Fatalf("load frameworks: %v", err)
	}
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	rep, err := engine.Scan(plan, engine.Options{
		Frameworks:  fw,
		Severity:    "low",
		Diagnostics: true,
		Workers:     1,
	})
	if err != nil {
		t.Fatalf("engine.Scan: %v", err)
	}
	b := rep.Breakdown()
	rep.DiagnosticsSummary = &b
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	return rep, raw
}

func TestCompareIdenticalAndLineMove(t *testing.T) {
	before := makeReport(10, "id-1")
	before.Groups[0].Findings[0].Witness.Value = "loop at line 10 modeled with 0 iterations, 0 checks executed"
	moved := makeReport(42, "id-1")
	moved.Groups[0].Findings[0].Witness.Value = "loop at line 42 modeled with 0 iterations, 0 checks executed"

	diff, err := Compare(before, moved)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.Empty() {
		t.Fatalf("expected empty diff for line-only move, got %+v", diff)
	}

	// Semantic witness change at same or different line must still be reported.
	changed := makeReport(42, "id-1")
	changed.Groups[0].Findings[0].Witness.Value = "loop at line 42 modeled with 1 iterations, 0 checks executed"
	diff2, err := Compare(before, changed)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff2.Changed) != 1 {
		t.Fatalf("expected semantic witness change to be reported, got %+v", diff2)
	}
}

func TestCompareAddedLostChangedAndVersions(t *testing.T) {
	before := makeReport(10, "id-1", "id-2")
	before.Run.Version = "base-sha"
	before.Run.Catalog = "cat-base"
	before.Run.Source = "src-base"

	after := makeReport(10, "id-2", "id-3")
	after.Run.Version = "cand-sha"
	after.Run.Catalog = "cat-cand"
	after.Run.Source = "src-cand"
	after.Groups[0].Findings[0].Rule.Severity = "high"

	diff, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Empty() {
		t.Fatal("expected non-empty diff")
	}
	if diff.BaseVersion != "base-sha" || diff.CandVersion != "cand-sha" {
		t.Fatalf("versions = (%q, %q), want (base-sha, cand-sha)", diff.BaseVersion, diff.CandVersion)
	}
	if diff.BaseCatalog != "cat-base" || diff.CandCatalog != "cat-cand" {
		t.Fatalf("catalogs = (%q, %q), want (cat-base, cat-cand)", diff.BaseCatalog, diff.CandCatalog)
	}
	if diff.BaseSource != "src-base" || diff.CandSource != "src-cand" {
		t.Fatalf("sources = (%q, %q), want (src-base, src-cand)", diff.BaseSource, diff.CandSource)
	}
	if len(diff.Added) != 1 || diff.Added[0].ID != "id-3" {
		t.Fatalf("added = %+v, want [id-3]", diff.Added)
	}
	if len(diff.Lost) != 1 || diff.Lost[0].ID != "id-1" {
		t.Fatalf("lost = %+v, want [id-1]", diff.Lost)
	}
	if len(diff.Changed) != 1 || diff.Changed[0].ID != "id-2" {
		t.Fatalf("changed = %+v, want [id-2]", diff.Changed)
	}
}

func TestDecodeReportRejectsEmptyAndMalformed(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"empty", ""},
		{"whitespace", "   \n\t  "},
		{"null", "null"},
		{"array", "[]"},
		{"empty_object", "{}"},
		{"missing_run", `{"groups":[]}`},
		{"empty_run", `{"run":{},"groups":[]}`},
		{"wrong_schema", `{"run":{"schema":"thinmint.report/v0"},"groups":[]}`},
		{"truncated_json", `{"run":{"schema":"thinmint.report/v1"`},
		{"trailing_garbage", `{"run":{"schema":"thinmint.report/v1"},"groups":[]} trailing`},
		{"negative_count", `{"run":{"schema":"thinmint.report/v1","files":-1},"groups":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeReport([]byte(tc.body)); err == nil {
				t.Fatalf("DecodeReport(%q) succeeded, want error", tc.body)
			}
		})
	}
}

func TestCompareRejectsNilAndEmptyReportStructs(t *testing.T) {
	valid := makeReport(1, "id-1")
	if _, err := Compare(nil, valid); err == nil {
		t.Fatal("expected error for nil baseline")
	}
	if _, err := Compare(valid, nil); err == nil {
		t.Fatal("expected error for nil candidate")
	}
	if _, err := Compare(&engine.Report{}, valid); err == nil {
		t.Fatal("expected error for empty baseline struct")
	}
	if _, err := Compare(valid, &engine.Report{}); err == nil {
		t.Fatal("expected error for empty candidate struct")
	}
}

func TestRejectsDuplicateAndEmptyFindingIDs(t *testing.T) {
	dupSameGroup := makeReport(10, "id-dup", "id-dup")
	if err := ValidateReport(dupSameGroup); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("ValidateReport(dupSameGroup) = %v, want duplicate finding ID error", err)
	}
	if _, err := Compare(makeReport(10, "id-1"), dupSameGroup); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("Compare(valid, dupSameGroup) = %v, want duplicate finding ID error", err)
	}

	dupAcrossGroups := makeReport(10, "id-dup")
	dupAcrossGroups.Groups = append(dupAcrossGroups.Groups, &engine.Group{
		Test:        "TestB",
		Language:    "go",
		Declaration: graph.Span{Path: "b_test.go", Line: 20},
		Findings: []engine.Finding{{
			ID:   "id-dup",
			Rule: query.Rule{ID: "T621", Severity: "medium"},
		}},
	})
	if err := ValidateReport(dupAcrossGroups); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("ValidateReport(dupAcrossGroups) = %v, want duplicate finding ID error", err)
	}

	emptyID := makeReport(10, "")
	if err := ValidateReport(emptyID); err == nil || !strings.Contains(err.Error(), "empty ID") {
		t.Fatalf("ValidateReport(emptyID) = %v, want empty ID error", err)
	}
}

func TestIncompleteScansCannotMasqueradeAsParityOrCleanLosses(t *testing.T) {
	t.Run("truncated_with_dropped_findings", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10)
		after.Run.Truncated = 4

		diff, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("expected Incomplete=true and Empty()=false, got %+v", diff)
		}
		if diff.TruncatedAfter != 4 {
			t.Fatalf("TruncatedAfter = %d, want 4", diff.TruncatedAfter)
		}
	})

	t.Run("truncated_with_identical_findings_is_not_parity", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10, "id-1")
		after.Run.Truncated = 1

		diff, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("truncated scan must not report Empty()==true: %+v", diff)
		}
	})

	t.Run("warnings_and_parse_loss", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10, "id-1")
		after.Run.Warnings = []string{"T621: witness limit"}
		after.DiagnosticsSummary = &engine.Breakdown{
			Affected: []engine.Diagnostic{{
				Stage:       "parse_loss",
				Test:        "TestBroken",
				Declaration: graph.Span{Path: "broken_test.go", Line: 5},
			}},
		}

		diff, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("expected Incomplete=true for warnings/parse_loss: %+v", diff)
		}
		if len(diff.WarningsAdded) != 1 || len(diff.ParseLossAdded) != 1 {
			t.Fatalf("warnings_added=%v parse_loss_added=%v, want 1 each", diff.WarningsAdded, diff.ParseLossAdded)
		}
	})

	t.Run("stable_baseline_warning_same_revision_is_parity", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Truncated = 1
		before.Run.Warnings = []string{"flag_groups_test.go:164: T623: tuple budget exhausted"}
		after := makeReport(10, "id-1")
		after.Run.Truncated = 1
		after.Run.Warnings = []string{"flag_groups_test.go:164: T623: tuple budget exhausted"}

		diff, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.Incomplete || !diff.Empty() {
			t.Fatalf("identical baseline and candidate with stable warning should be parity: %+v", diff)
		}

		// Removing a warning is a non-empty improvement diff (not incomplete).
		improved := makeReport(10, "id-1")
		diff2, err := Compare(before, improved)
		if err != nil {
			t.Fatal(err)
		}
		if diff2.Incomplete || diff2.Empty() || diff2.TruncatedDelta != -1 || len(diff2.WarningsRemoved) != 1 {
			t.Fatalf("expected non-empty improvement diff, got %+v", diff2)
		}
	})

	t.Run("zero_tests_after_nonzero_baseline", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Files = 3
		before.Run.Tests = 12
		after := makeReport(10)
		after.Run.Files = 0
		after.Run.Tests = 0

		diff, err := Compare(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("dropped files/tests must mark Incomplete: %+v", diff)
		}
		if diff.FilesDelta != -3 || diff.TestsDelta != -12 {
			t.Fatalf("deltas = (files=%d, tests=%d), want (-3, -12)", diff.FilesDelta, diff.TestsDelta)
		}
	})
}

func TestResolutionChanges(t *testing.T) {
	before := makeReport(10, "id-1")
	before.Run.Unresolved = 1
	before.DiagnosticsSummary = &engine.Breakdown{
		Affected: []engine.Diagnostic{{
			Stage:       "incomplete_graph",
			Test:        "TestOldUnresolved",
			Declaration: graph.Span{Path: "old_test.go", Line: 3},
			Unresolved:  true,
		}},
	}
	after := makeReport(10, "id-1")
	after.Run.Unresolved = 2
	after.DiagnosticsSummary = &engine.Breakdown{
		Affected: []engine.Diagnostic{
			{
				Stage:       "incomplete_graph",
				Test:        "TestNewUnresolvedA",
				Declaration: graph.Span{Path: "new_test.go", Line: 7},
				Unresolved:  true,
			},
			{
				Stage:       "incomplete_graph",
				Test:        "TestNewUnresolvedB",
				Declaration: graph.Span{Path: "new_test.go", Line: 17},
				Unresolved:  true,
			},
		},
	}

	diff, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Empty() {
		t.Fatal("expected non-empty diff on resolution changes")
	}
	if diff.UnresolvedDelta != 1 {
		t.Fatalf("UnresolvedDelta = %d, want 1", diff.UnresolvedDelta)
	}
	if len(diff.BecameResolved) != 1 || diff.BecameResolved[0] != "old_test.go::TestOldUnresolved" {
		t.Fatalf("BecameResolved = %v", diff.BecameResolved)
	}
	if len(diff.BecameUnresolved) != 2 {
		t.Fatalf("BecameUnresolved = %v, want 2 entries", diff.BecameUnresolved)
	}
}

func TestValidZeroFindingProductionReportVsMalformed(t *testing.T) {
	cleanSrc := `package sample

import "testing"

func add(a, b int) int { return a + b }

func TestAdd(t *testing.T) {
	got := add(1, 2)
	if got != 3 {
		t.Fatalf("got %d, want 3", got)
	}
}
`
	rep, raw := scanRealFixture(t, map[string]string{"clean_test.go": cleanSrc}, nil)
	if rep.Run.Schema != ExpectedSchema {
		t.Fatalf("production schema = %q, want %q", rep.Run.Schema, ExpectedSchema)
	}
	if len(rep.Groups) != 0 {
		t.Fatalf("expected 0 findings on clean test, got %d groups", len(rep.Groups))
	}

	decoded1, err := DecodeReport(raw)
	if err != nil {
		t.Fatalf("DecodeReport(valid zero-finding production output): %v", err)
	}
	decoded2, err := DecodeReport(raw)
	if err != nil {
		t.Fatalf("DecodeReport second copy: %v", err)
	}
	diff, err := Compare(decoded1, decoded2)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.Empty() || diff.Incomplete {
		t.Fatalf("expected clean parity for valid zero-finding report, got %+v", diff)
	}

	// Contrast: empty object or truncated prefix of the real JSON must fail closed.
	if _, err := DecodeReport([]byte("{}")); err == nil {
		t.Fatal("expected error for {}")
	}
	if _, err := DecodeReport(raw[:len(raw)/2]); err == nil {
		t.Fatal("expected error for truncated production JSON")
	}
}

func TestRealScanLineMovementAndMutationControls(t *testing.T) {
	weakSrc := `package sample

import "testing"

func TestEmptyLoop(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`
	movedSrc := strings.Repeat("\n// padding line\n", 15) + weakSrc

	cleanSrc := `package sample

import "testing"

func TestEmptyLoop(t *testing.T) {
	items := []int{1, 2}
	for _, x := range items {
		if x < 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`

	// Line-movement control: shifting lines must yield 0 parity diff.
	baseRep, baseRaw := scanRealFixture(t, map[string]string{"sample_test.go": weakSrc}, nil)
	movedRep, movedRaw := scanRealFixture(t, map[string]string{"sample_test.go": movedSrc}, nil)
	if len(baseRep.Groups) == 0 || len(baseRep.Groups[0].Findings) == 0 {
		t.Fatalf("expected finding on weakSrc, got %+v", baseRep.Groups)
	}
	if baseRep.Groups[0].Declaration.Line == movedRep.Groups[0].Declaration.Line {
		t.Fatalf("expected declaration line to move, both at line %d", baseRep.Groups[0].Declaration.Line)
	}
	dBase, err := DecodeReport(baseRaw)
	if err != nil {
		t.Fatal(err)
	}
	dMoved, err := DecodeReport(movedRaw)
	if err != nil {
		t.Fatal(err)
	}
	moveDiff, err := Compare(dBase, dMoved)
	if err != nil {
		t.Fatal(err)
	}
	if !moveDiff.Empty() {
		t.Fatalf("line-only movement produced non-empty diff: %+v", moveDiff)
	}

	// Mutation control: weakening a clean test must surface added finding(s).
	_, cleanRaw := scanRealFixture(t, map[string]string{"sample_test.go": cleanSrc}, nil)
	dClean, err := DecodeReport(cleanRaw)
	if err != nil {
		t.Fatal(err)
	}
	mutDiff, err := Compare(dClean, dBase)
	if err != nil {
		t.Fatal(err)
	}
	if mutDiff.Empty() || len(mutDiff.Added) == 0 || len(mutDiff.Lost) != 0 {
		t.Fatalf("weakening clean test should add findings without losses, got %+v", mutDiff)
	}
}

func TestSampleEveryN(t *testing.T) {
	entries := []Entry{
		{ID: "1", RuleID: "T621", Surface: "go"},
		{ID: "2", RuleID: "T621", Surface: "go"},
		{ID: "3", RuleID: "T621", Surface: "go"},
		{ID: "4", RuleID: "T621", Surface: "go"},
		{ID: "5", RuleID: "T621", Surface: "py"},
		{ID: "6", RuleID: "T621", Surface: "py"},
	}
	got := SampleEveryN(entries, 2)
	if len(got) != 3 || got[0].ID != "1" || got[1].ID != "3" || got[2].ID != "5" {
		t.Fatalf("SampleEveryN(2) = %+v, want IDs 1, 3, 5", got)
	}
}
