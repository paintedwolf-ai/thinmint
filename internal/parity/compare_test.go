package parity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func makeReport(line int, ids ...string) *engine.Report {
	var findings []engine.Finding
	for _, id := range ids {
		findings = append(findings, engine.Finding{
			ID:          id,
			Rule:        query.Rule{ID: "T621", Severity: "medium", Claim: "cannot_fail"},
			Span:        graph.Span{Path: "a_test.go", Line: line},
			ReplayScope: "expression",
			Witness:     &engine.Witness{Type: "feasible_path", Value: "empty", Assumptions: "none"},
		})
	}
	groups := []*engine.Group{}
	after := map[string]int{}
	if len(findings) > 0 {
		groups = append(groups, &engine.Group{
			Test:        "TestA",
			Language:    "go",
			Severity:    "medium",
			Declaration: graph.Span{Path: "a_test.go", Line: line},
			Findings:    findings,
		})
		after["medium"] = 1
	}
	return &engine.Report{
		Run: engine.Run{
			Schema:          ExpectedSchema,
			Version:         "test-rev",
			OperatorVersion: "1",
			Catalog:         "cat-digest",
			Source:          "src-digest",
			Frameworks:      "fw-digest",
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

func scanRealFixture(t *testing.T, files map[string]string, ruleSources []query.Source) (*engine.Report, []byte) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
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

	sources, err := query.LoadModules(filepath.Join(root, "predicates"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ruleSources) == 0 {
		ruleSources, err = query.LoadModules(filepath.Join(root, "rules"))
		if err != nil {
			t.Fatal(err)
		}
	}
	plan, err := query.Compile(append(sources, ruleSources...), engine.Registry())
	if err != nil {
		t.Fatalf("compile rules: %v", err)
	}
	fw := frameworks.Builtin()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()
	testgit.IsolateProcess(t)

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

func compareScans(before, after *engine.Report) (Diff, error) {
	b, err := prepare(before)
	if err != nil {
		return Diff{}, err
	}
	a, err := prepare(after)
	if err != nil {
		return Diff{}, err
	}
	return compare(b, a), nil
}

func TestCompareIdenticalLineMoveAndWitnessFidelity(t *testing.T) {
	before := makeReport(10, "id-1")
	moved := makeReport(42, "id-1")

	diff, err := compareScans(before, moved)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.CompleteParity() || diff.PartialParity() || diff.Status() != "complete_parity" {
		t.Fatalf("expected complete parity for line-only move, got %+v", diff)
	}

	// Literal witness text containing "line 1" vs "line 2" must NOT be rewritten away.
	litA := makeReport(10, "id-1")
	litA.Groups[0].Findings[0].Witness.Value = `"line 1"`
	litB := makeReport(10, "id-1")
	litB.Groups[0].Findings[0].Witness.Value = `"line 2"`
	litDiff, err := compareScans(litA, litB)
	if err != nil {
		t.Fatal(err)
	}
	if len(litDiff.Changed) != 1 {
		t.Fatalf("literal witness text change (line 1 -> line 2) must report Changed, got %+v", litDiff)
	}

	// Same ID + witness value with changed Assumptions must report Changed.
	assumpChanged := makeReport(10, "id-1")
	assumpChanged.Groups[0].Findings[0].Witness.Assumptions = "assumes helper returns nil"
	assumpDiff, err := compareScans(before, assumpChanged)
	if err != nil {
		t.Fatal(err)
	}
	if len(assumpDiff.Changed) != 1 || assumpDiff.Changed[0].After.Assumptions != "assumes helper returns nil" {
		t.Fatalf("changed Assumptions must report Changed, got %+v", assumpDiff)
	}

	// Changed Witness.Type must report Changed.
	typeChanged := makeReport(10, "id-1")
	typeChanged.Groups[0].Findings[0].Witness.Type = "substitution"
	typeDiff, err := compareScans(before, typeChanged)
	if err != nil {
		t.Fatal(err)
	}
	if len(typeDiff.Changed) != 1 || typeDiff.Changed[0].After.WitnessType != "substitution" {
		t.Fatalf("changed Witness.Type must report Changed, got %+v", typeDiff)
	}

	// Changed ReplayScope must report Changed.
	scopeChanged := makeReport(10, "id-1")
	scopeChanged.Groups[0].Findings[0].ReplayScope = "function"
	scopeDiff, err := compareScans(before, scopeChanged)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopeDiff.Changed) != 1 || scopeDiff.Changed[0].After.ReplayScope != "function" {
		t.Fatalf("changed ReplayScope must report Changed, got %+v", scopeDiff)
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

	diff, err := compareScans(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Empty() || diff.Status() != "diff" {
		t.Fatalf("expected diff status, got %+v", diff)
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

func TestDecodeReportRejectsEmptyStubsAndInconsistentGroups(t *testing.T) {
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
		{"schema_only_stub", `{"run":{"schema":"thinmint.report/v1"}}`},
		{"schema_stub_with_groups", `{"run":{"schema":"thinmint.report/v1"},"groups":[]}`},
		{"wrong_schema", `{"run":{"schema":"thinmint.report/v0","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{}},"groups":[]}`},
		{"missing_groups_field", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{}}}`},
		{"null_group_element", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{"medium":1}},"groups":[null]}`},
		{"retained_group_empty_findings", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{"medium":1}},"groups":[{"test":"TestA","language":"go","severity":"medium","findings":[]}]}`},
		{"retained_group_null_findings", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{"medium":1}},"groups":[{"test":"TestA","language":"go","severity":"medium","findings":null}]}`},
		{"stripped_groups_vs_after_filter", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{"medium":2}},"groups":[]}`},
		{"truncated_json", `{"run":{"schema":"thinmint.report/v1"`},
		{"trailing_garbage", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","languages":{},"before_filter":{},"after_filter":{}},"groups":[]} trailing`},
		{"negative_count", `{"run":{"schema":"thinmint.report/v1","version":"v1","operator_version":"1","source_digest":"s","catalog_digest":"c","frameworks_digest":"f","files":-1,"languages":{},"before_filter":{},"after_filter":{}},"groups":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeReport([]byte(tc.body)); err == nil {
				t.Fatalf("decodeReport(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestCompareRejectsNilAndEmptyReportStructs(t *testing.T) {
	valid := makeReport(1, "id-1")
	if _, err := compareScans(nil, valid); err == nil {
		t.Fatal("expected error for nil baseline")
	}
	if _, err := compareScans(valid, nil); err == nil {
		t.Fatal("expected error for nil candidate")
	}
	if _, err := compareScans(&engine.Report{}, valid); err == nil {
		t.Fatal("expected error for empty baseline struct")
	}
	if _, err := compareScans(valid, &engine.Report{}); err == nil {
		t.Fatal("expected error for empty candidate struct")
	}
}

func TestRejectsDuplicateAndEmptyFindingIDs(t *testing.T) {
	dupSameGroup := makeReport(10, "id-dup", "id-dup")
	if _, err := prepare(dupSameGroup); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("prepare(dupSameGroup) = %v, want duplicate finding ID error", err)
	}
	if _, err := compareScans(makeReport(10, "id-1"), dupSameGroup); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("compareScans(valid, dupSameGroup) = %v, want duplicate finding ID error", err)
	}

	dupAcrossGroups := makeReport(10, "id-dup")
	dupAcrossGroups.Groups = append(dupAcrossGroups.Groups, &engine.Group{
		Test:        "TestB",
		Language:    "go",
		Severity:    "medium",
		Declaration: graph.Span{Path: "b_test.go", Line: 20},
		Findings: []engine.Finding{{
			ID:   "id-dup",
			Rule: query.Rule{ID: "T621", Severity: "medium"},
		}},
	})
	dupAcrossGroups.Run.After["medium"] = 2
	if _, err := prepare(dupAcrossGroups); err == nil || !strings.Contains(err.Error(), "duplicate finding ID") {
		t.Fatalf("prepare(dupAcrossGroups) = %v, want duplicate finding ID error", err)
	}

	emptyID := makeReport(10, "")
	if _, err := prepare(emptyID); err == nil || !strings.Contains(err.Error(), "empty ID") {
		t.Fatalf("prepare(emptyID) = %v, want empty ID error", err)
	}
}

func TestIncompleteScansAndPartialParityDistinction(t *testing.T) {
	t.Run("truncated_with_dropped_findings", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10)
		after.Run.Truncated = 4

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() || diff.Status() != "incomplete" {
			t.Fatalf("expected Incomplete=true and Empty()=false, got %+v", diff)
		}
		if diff.TruncatedAfter != 4 || diff.TruncatedDelta != 4 {
			t.Fatalf("TruncatedAfter=%d TruncatedDelta=%d, want 4", diff.TruncatedAfter, diff.TruncatedDelta)
		}
	})

	t.Run("truncated_with_identical_findings_is_not_parity", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10, "id-1")
		after.Run.Truncated = 1

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("newly truncated scan must not report Empty()==true: %+v", diff)
		}
	})

	t.Run("coverage_gaps", func(t *testing.T) {
		before := makeReport(10, "id-1")
		after := makeReport(10, "id-1")
		after.Run.Errors = []engine.Unanalyzed{{Path: "scanner.py", Reason: "failed"}}
		after.Run.UnanalyzedPaths = []engine.Unanalyzed{{Path: "missing.py", Reason: "unread"}}
		after.Run.GateCuts = []engine.Notice{{Path: "large.py", Line: 2, Rule: "R", Reason: "limit"}}
		diff, err := compareScans(before, after)
		if err != nil || !diff.Incomplete || diff.Empty() || len(diff.WarningsAdded) != 3 {
			t.Fatalf("missing coverage differences: %v %+v", err, diff)
		}
		for n := range after.Run.Coverage(true) {
			if !slices.Contains(diff.WarningsAdded, n.String()) {
				t.Errorf("missing %v from %v", n, diff.WarningsAdded)
			}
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

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.Empty() {
			t.Fatalf("expected Incomplete=true for new warnings/parse_loss: %+v", diff)
		}
		if len(diff.WarningsAdded) != 1 || len(diff.ParseLossAdded) != 1 {
			t.Fatalf("warnings_added=%v parse_loss_added=%v, want 1 each", diff.WarningsAdded, diff.ParseLossAdded)
		}
	})

	t.Run("identical_partial_reports_surface_partial_parity_and_limitations", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Truncated = 1
		before.Run.Warnings = []string{"flag_groups_test.go:164: T623: tuple budget exhausted"}
		after := makeReport(10, "id-1")
		after.Run.Truncated = 1
		after.Run.Warnings = []string{"flag_groups_test.go:164: T623: tuple budget exhausted"}

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.Incomplete || !diff.Empty() {
			t.Fatalf("identical partial scans should agree over observed data: %+v", diff)
		}
		if diff.CompleteParity() || !diff.PartialParity() || diff.Status() != "partial_parity" {
			t.Fatalf("expected partial_parity (not complete_parity), got status=%q limitations=%v", diff.Status(), diff.ObservedLimitations)
		}
		if len(diff.ObservedLimitations) < 2 {
			t.Fatalf("expected truncated & warnings in ObservedLimitations, got %v", diff.ObservedLimitations)
		}

		// Removing a warning is a non-empty improvement diff (not incomplete).
		improved := makeReport(10, "id-1")
		diff2, err := compareScans(before, improved)
		if err != nil {
			t.Fatal(err)
		}
		if diff2.Incomplete || diff2.Empty() || diff2.TruncatedDelta != -1 || len(diff2.WarningsRemoved) != 1 {
			t.Fatalf("expected non-empty improvement diff, got %+v", diff2)
		}
	})

	t.Run("stripped_diagnostics_does_not_claim_resolution_changes", func(t *testing.T) {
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
		after.Run.Unresolved = 1
		after.DiagnosticsSummary = nil

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.ResolutionKnown || !diff.Incomplete || diff.Empty() {
			t.Fatalf("stripped diagnostics must set ResolutionKnown=false, Incomplete=true: %+v", diff)
		}
		if len(diff.BecameResolved) != 0 || len(diff.BecameUnresolved) != 0 {
			t.Fatalf("must not fabricate resolution changes when diagnostics are missing: resolved=%v unresolved=%v", diff.BecameResolved, diff.BecameUnresolved)
		}
	})

	t.Run("affected_unresolved_mismatch_does_not_claim_resolution", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Unresolved = 2
		before.DiagnosticsSummary = &engine.Breakdown{
			Affected: []engine.Diagnostic{
				{
					Stage:       "incomplete_graph",
					Test:        "TestUnresA",
					Declaration: graph.Span{Path: "a_test.go", Line: 3},
					Unresolved:  true,
				},
				{
					Stage:       "incomplete_graph",
					Test:        "TestUnresB",
					Declaration: graph.Span{Path: "b_test.go", Line: 9},
					Unresolved:  true,
				},
			},
		}
		// Remove one unresolved entry from affected while keeping run.unresolved_tests=2
		// and keeping affected non-nil: must NOT report TestUnresB as resolved!
		after := makeReport(10, "id-1")
		after.Run.Unresolved = 2
		after.DiagnosticsSummary = &engine.Breakdown{
			Affected: []engine.Diagnostic{
				{
					Stage:       "incomplete_graph",
					Test:        "TestUnresA",
					Declaration: graph.Span{Path: "a_test.go", Line: 3},
					Unresolved:  true,
				},
			},
		}

		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.ResolutionKnown || !diff.Incomplete || diff.Empty() {
			t.Fatalf("inconsistent affected unresolved count must mark Incomplete & ResolutionKnown=false: %+v", diff)
		}
		if len(diff.BecameResolved) != 0 || len(diff.BecameUnresolved) != 0 {
			t.Fatalf("must not fabricate resolution when affected disagrees with run.unresolved_tests: resolved=%v unresolved=%v", diff.BecameResolved, diff.BecameUnresolved)
		}

		// Valid empty diagnostics (unresolved_tests == 0, affected: []) must still pass cleanly.
		cleanA := makeReport(10, "id-1")
		cleanB := makeReport(10, "id-1")
		cleanDiff, err := compareScans(cleanA, cleanB)
		if err != nil {
			t.Fatal(err)
		}
		if !cleanDiff.ResolutionKnown || !cleanDiff.CompleteParity() {
			t.Fatalf("valid empty diagnostics should report CompleteParity & ResolutionKnown=true: %+v", cleanDiff)
		}
	})

	t.Run("zero_tests_after_nonzero_baseline", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Files = 3
		before.Run.Tests = 12
		after := makeReport(10)
		after.Run.Files = 0
		after.Run.Tests = 0

		diff, err := compareScans(before, after)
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

	diff, err := compareScans(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if !diff.ResolutionKnown || diff.Empty() {
		t.Fatalf("expected ResolutionKnown=true and non-empty diff, got %+v", diff)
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

func TestValidZeroFindingProductionReportVsMutations(t *testing.T) {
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

	decoded1, err := decodeReport(raw)
	if err != nil {
		t.Fatalf("decodeReport(valid zero-finding production output): %v", err)
	}
	decoded2, err := decodeReport(raw)
	if err != nil {
		t.Fatalf("decodeReport second copy: %v", err)
	}
	diff := compare(decoded1, decoded2)
	if !diff.CompleteParity() || diff.Incomplete {
		t.Fatalf("expected complete parity for valid zero-finding report, got %+v", diff)
	}

	// Contrast against mutations of the real report:
	// 1. Minimal schema stub must be rejected.
	if _, err := decodeReport([]byte(`{"run":{"schema":"thinmint.report/v1"}}`)); err == nil {
		t.Fatal("expected error for schema-only stub")
	}
	// 2. Truncated prefix of real JSON must be rejected.
	if _, err := decodeReport(raw[:len(raw)/2]); err == nil {
		t.Fatal("expected error for truncated production JSON")
	}
	// 3. Stripping diagnostics from real JSON must mark comparison Incomplete (never clean parity).
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	diagnostics, ok := obj["diagnostics"].(map[string]any)
	if !ok || diagnostics["observations"] == nil || diagnostics["affected"] == nil || diagnostics["languages"] == nil {
		t.Fatal("missing declaration diagnostics")
	}
	if _, duplicate := diagnostics["run"]; duplicate {
		t.Fatal("diagnostics repeated the report's run metadata")
	}
	delete(obj, "diagnostics")
	noDiagRaw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	noDiagRep, err := decodeReport(noDiagRaw)
	if err != nil {
		t.Fatalf("decodeReport(no diagnostics): %v", err)
	}
	noDiagDiff := compare(decoded1, noDiagRep)
	if !noDiagDiff.Incomplete || noDiagDiff.ResolutionKnown || noDiagDiff.Empty() {
		t.Fatalf("stripped diagnostics must not yield clean parity: %+v", noDiagDiff)
	}
}

func TestRealScanLineMovementMutationAndStrippedGroups(t *testing.T) {
	weakSrc := `package sample

import "testing"

func TestConstant(t *testing.T) {
	if 1 != 1 {
		t.Fatal("unreachable")
	}
}
`
	movedSrc := `package sample

import "testing"
` + strings.Repeat("\n// padding line\n", 15) + `
func TestConstant(t *testing.T) {
	if 1 != 1 {
		t.Fatal("unreachable")
	}
}
`

	cleanSrc := `package sample

import "testing"

func add(a, b int) int { return a + b }

func TestConstant(t *testing.T) {
	got := add(1, 2)
	if got != 3 {
		t.Fatalf("got %d", got)
	}
}
`

	// Line-movement control: shifting lines must yield complete parity without witness rewriting.
	baseRep, baseRaw := scanRealFixture(t, map[string]string{"sample_test.go": weakSrc}, nil)
	movedRep, movedRaw := scanRealFixture(t, map[string]string{"sample_test.go": movedSrc}, nil)
	if len(baseRep.Groups) == 0 || len(baseRep.Groups[0].Findings) == 0 {
		t.Fatalf("expected finding on weakSrc, got %+v", baseRep.Groups)
	}
	if baseRep.Groups[0].Declaration.Line == movedRep.Groups[0].Declaration.Line {
		t.Fatalf("expected declaration line to move, both at line %d", baseRep.Groups[0].Declaration.Line)
	}
	dBase, err := decodeReport(baseRaw)
	if err != nil {
		t.Fatal(err)
	}
	dMoved, err := decodeReport(movedRaw)
	if err != nil {
		t.Fatal(err)
	}
	moveDiff := compare(dBase, dMoved)
	if !moveDiff.Empty() || moveDiff.CompleteParity() || !moveDiff.PartialParity() {
		t.Fatalf("line-only movement across distinct source digests must yield empty partial parity, got %+v", moveDiff)
	}
	sameDiff := compare(dBase, dBase)
	if !sameDiff.CompleteParity() {
		t.Fatalf("identical report must yield complete parity, got %+v", sameDiff)
	}

	// Stripping groups from a real finding-bearing report must fail closed (never report confident losses).
	var obj map[string]any
	if err := json.Unmarshal(baseRaw, &obj); err != nil {
		t.Fatal(err)
	}
	obj["groups"] = []any{}
	strippedRaw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeReport(strippedRaw); err == nil {
		t.Fatal("stripping groups while run.after_filter claims findings must be rejected")
	}

	// Stripping findings from a retained group (while keeping groups count & after_filter intact)
	// must also fail closed instead of yielding clean lost findings.
	var retainedObj map[string]any
	if err := json.Unmarshal(baseRaw, &retainedObj); err != nil {
		t.Fatal(err)
	}
	retainedGroups := retainedObj["groups"].([]any)
	retainedGroups[0].(map[string]any)["findings"] = []any{}
	retainedRaw, err := json.Marshal(retainedObj)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeReport(retainedRaw); err == nil {
		t.Fatal("stripping findings from a retained group must be rejected")
	}

	// Mutation control: weakening a clean test must surface added finding(s).
	_, cleanRaw := scanRealFixture(t, map[string]string{"sample_test.go": cleanSrc}, nil)
	dClean, err := decodeReport(cleanRaw)
	if err != nil {
		t.Fatal(err)
	}
	mutDiff := compare(dClean, dBase)
	if mutDiff.Empty() || len(mutDiff.Added) == 0 || len(mutDiff.Lost) != 0 {
		t.Fatalf("weakening clean test should add findings without losses, got %+v", mutDiff)
	}
}

func TestRealScanAffectedUnresolvedMismatch(t *testing.T) {
	unresSrc := `package fixture

import "testing"

func TestPrivate(t *testing.T) {
	outside.Unknown()
	outside.Another()
}
`
	rep, raw := scanRealFixture(t, map[string]string{"private_test.go": unresSrc}, nil)
	if rep.Run.Unresolved < 1 {
		t.Fatalf("expected unresolved_tests >= 1, got %d", rep.Run.Unresolved)
	}
	base, err := decodeReport(raw)
	if err != nil {
		t.Fatal(err)
	}

	// Mutate raw JSON by removing one unresolved entry from diagnostics.affected
	// while keeping the affected array present and run.unresolved_tests unchanged.
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	diag := obj["diagnostics"].(map[string]any)
	affected := diag["affected"].([]any)
	filtered := make([]any, 0, len(affected))
	removedOne := false
	for _, item := range affected {
		m := item.(map[string]any)
		if !removedOne && m["unresolved"] == true {
			removedOne = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !removedOne {
		t.Fatal("expected at least one unresolved entry in diagnostics.affected")
	}
	diag["affected"] = filtered
	mutRaw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	mutated, err := decodeReport(mutRaw)
	if err != nil {
		t.Fatalf("decodeReport(mutated): %v", err)
	}
	diff := compare(base, mutated)
	if diff.ResolutionKnown || !diff.Incomplete || diff.Empty() {
		t.Fatalf("removing unresolved entry from affected must mark Incomplete and ResolutionKnown=false: %+v", diff)
	}
	if len(diff.BecameResolved) != 0 || len(diff.BecameUnresolved) != 0 {
		t.Fatalf("must not report spurious resolution changes: resolved=%v unresolved=%v", diff.BecameResolved, diff.BecameUnresolved)
	}
}

func TestSampleEveryNAndChanged(t *testing.T) {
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

	changed := []ChangedEntry{
		{ID: "c1", RuleID: "T621", Surface: "go"},
		{ID: "c2", RuleID: "T621", Surface: "go"},
		{ID: "c3", RuleID: "T621", Surface: "go"},
		{ID: "c4", RuleID: "T621", Surface: "py"},
	}
	gotChg := SampleChangedEveryN(changed, 2)
	if len(gotChg) != 3 || gotChg[0].ID != "c1" || gotChg[1].ID != "c3" || gotChg[2].ID != "c4" {
		t.Fatalf("SampleChangedEveryN(2) = %+v, want IDs c1, c3, c4", gotChg)
	}
}

func TestCompareEvidenceRecommendationWitnessValidationAndGroupChange(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*engine.Report)
		check  func(*testing.T, ChangedEntry)
	}{
		{
			name:   "evidence",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].Evidence = "updated evidence" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.Evidence != "updated evidence" {
					t.Fatalf("Evidence = %q", c.After.Evidence)
				}
			},
		},
		{
			name:   "recommendation",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].Recommendation = "assert exact output" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.Recommendation != "assert exact output" {
					t.Fatalf("Recommendation = %q", c.After.Recommendation)
				}
			},
		},
		{
			name:   "recommended_check",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].RecommendedCheck = "assert got == want" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.RecommendedCheck != "assert got == want" {
					t.Fatalf("RecommendedCheck = %q", c.After.RecommendedCheck)
				}
			},
		},
		{
			name:   "advice_variant",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].AdviceVariant = "strict" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.AdviceVariant != "strict" {
					t.Fatalf("AdviceVariant = %q", c.After.AdviceVariant)
				}
			},
		},
		{
			name:   "witness_validated",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].Witness.Validated = true },
			check: func(t *testing.T, c ChangedEntry) {
				if !c.After.WitnessValidated || c.Before.WitnessValidated {
					t.Fatalf("WitnessValidated before=%v after=%v", c.Before.WitnessValidated, c.After.WitnessValidated)
				}
			},
		},
		{
			name:   "witness_validated_value",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].Witness.ValidatedValue = `""` },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.WitnessValidatedValue != `""` {
					t.Fatalf("WitnessValidatedValue = %q", c.After.WitnessValidatedValue)
				}
			},
		},
		{
			name:   "witness_cause",
			mutate: func(r *engine.Report) { r.Groups[0].Findings[0].Witness.Cause = "constant_true" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.WitnessCause != "constant_true" {
					t.Fatalf("WitnessCause = %q", c.After.WitnessCause)
				}
			},
		},
		{
			name:   "group_change",
			mutate: func(r *engine.Report) { r.Groups[0].Change = "new" },
			check: func(t *testing.T, c ChangedEntry) {
				if c.After.GroupChange != "new" {
					t.Fatalf("GroupChange = %q", c.After.GroupChange)
				}
			},
		},
		{
			name:   "group_incomplete",
			mutate: func(r *engine.Report) { r.Groups[0].Incomplete = true },
			check: func(t *testing.T, c ChangedEntry) {
				if !c.After.GroupIncomplete || c.Before.GroupIncomplete {
					t.Fatalf("GroupIncomplete before=%v after=%v", c.Before.GroupIncomplete, c.After.GroupIncomplete)
				}
			},
		},
		{
			name:   "group_ambiguous_base",
			mutate: func(r *engine.Report) { r.Groups[0].AmbiguousBase = true },
			check: func(t *testing.T, c ChangedEntry) {
				if !c.After.GroupAmbiguousBase || c.Before.GroupAmbiguousBase {
					t.Fatalf("GroupAmbiguousBase before=%v after=%v", c.Before.GroupAmbiguousBase, c.After.GroupAmbiguousBase)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := makeReport(10, "id-1")
			after := makeReport(10, "id-1")
			tc.mutate(after)
			diff, err := compareScans(before, after)
			if err != nil {
				t.Fatal(err)
			}
			if diff.CompleteParity() || diff.Empty() || diff.Status() != "diff" {
				t.Fatalf("%s change must report diff, got status=%s %+v", tc.name, diff.Status(), diff)
			}
			if len(diff.Changed) != 1 {
				t.Fatalf("len(Changed) = %d, want 1", len(diff.Changed))
			}
			tc.check(t, diff.Changed[0])
		})
	}
}

func TestCompareRunCountersGateAndLimitTruncation(t *testing.T) {
	counterCases := []struct {
		name   string
		mutate func(*engine.Report)
		check  func(*testing.T, Diff)
	}{
		{
			name:   "support_delta",
			mutate: func(r *engine.Report) { r.Run.Support = 2 },
			check: func(t *testing.T, d Diff) {
				if d.SupportDelta != 2 {
					t.Fatalf("SupportDelta=%d", d.SupportDelta)
				}
			},
		},
		{
			name:   "checks_delta",
			mutate: func(r *engine.Report) { r.Run.Checks = 3 },
			check: func(t *testing.T, d Diff) {
				if d.ChecksDelta != 3 {
					t.Fatalf("ChecksDelta=%d", d.ChecksDelta)
				}
			},
		},
		{
			name:   "skipped_delta",
			mutate: func(r *engine.Report) { r.Run.Skipped = 2 },
			check: func(t *testing.T, d Diff) {
				if d.SkippedDelta != 2 {
					t.Fatalf("SkippedDelta=%d", d.SkippedDelta)
				}
			},
		},
		{
			name:   "unrecognized_delta",
			mutate: func(r *engine.Report) { r.Run.Unrecognized = 1 },
			check: func(t *testing.T, d Diff) {
				if d.UnrecognizedDelta != 1 {
					t.Fatalf("UnrecognizedDelta=%d", d.UnrecognizedDelta)
				}
			},
		},
		{
			name:   "unknown_relations_delta",
			mutate: func(r *engine.Report) { r.Run.Unknown = 4 },
			check: func(t *testing.T, d Diff) {
				if d.UnknownDelta != 4 {
					t.Fatalf("UnknownDelta=%d", d.UnknownDelta)
				}
			},
		},
		{
			name: "acknowledged_delta",
			mutate: func(r *engine.Report) {
				r.Run.Acknowledged = 1
				r.Acknowledged = []engine.AcknowledgedFinding{{ID: "id-9"}}
			},
			check: func(t *testing.T, d Diff) {
				if d.AcknowledgedDelta != 1 {
					t.Fatalf("AcknowledgedDelta=%d", d.AcknowledgedDelta)
				}
			},
		},
		{
			name:   "acknowledged_cannot_fail_delta",
			mutate: func(r *engine.Report) { r.Run.AcknowledgedCertain = 1 },
			check: func(t *testing.T, d Diff) {
				if d.AcknowledgedCertainDelta != 1 {
					t.Fatalf("AcknowledgedCertainDelta=%d", d.AcknowledgedCertainDelta)
				}
			},
		},
		{
			name: "stale_acknowledgements_delta",
			mutate: func(r *engine.Report) {
				r.Run.StaleAcknowledgements = 2
				r.StaleAcknowledgements = []engine.Acknowledgement{{ID: "id-8"}, {ID: "id-9"}}
			},
			check: func(t *testing.T, d Diff) {
				if d.StaleAcknowledgementsDelta != 2 {
					t.Fatalf("StaleAcknowledgementsDelta=%d", d.StaleAcknowledgementsDelta)
				}
			},
		},
	}

	for _, tc := range counterCases {
		t.Run(tc.name, func(t *testing.T) {
			before := makeReport(10, "id-1")
			after := makeReport(10, "id-1")
			tc.mutate(after)
			diff, err := compareScans(before, after)
			if err != nil {
				t.Fatal(err)
			}
			if diff.CompleteParity() || diff.Empty() || diff.Status() != "diff" {
				t.Fatalf("%s must report diff, got %+v", tc.name, diff)
			}
			tc.check(t, diff)
		})
	}

	// Two findings swapping Rule.Gate eligibility at constant gated count must report both as Changed.
	t.Run("gate_eligibility_swap_at_constant_count", func(t *testing.T) {
		before := makeReport(10, "id-1", "id-2")
		before.Groups[0].Findings[0].Rule.Gate = true
		before.Groups[0].Findings[1].Rule.Gate = false
		after := makeReport(10, "id-1", "id-2")
		after.Groups[0].Findings[0].Rule.Gate = false
		after.Groups[0].Findings[1].Rule.Gate = true
		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if len(diff.Changed) != 2 {
			t.Fatalf("gate swap must report 2 Changed entries, got %+v", diff.Changed)
		}
		if diff.CompleteParity() || diff.Empty() || diff.Status() != "diff" {
			t.Fatalf("gate swap must not report parity: %+v", diff)
		}
	})

	t.Run("base_unknown_is_compared", func(t *testing.T) {
		before, after := makeReport(10, "id-1"), makeReport(10, "id-1")
		after.Groups[0].Findings[0].BaseUnknown = true
		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if len(diff.Changed) != 1 || diff.Changed[0].Before.BaseUnknown || !diff.Changed[0].After.BaseUnknown || diff.Status() != "diff" {
			t.Fatalf("a finding whose base state became unknown must be reported: %+v", diff)
		}
	})

	// Unequal source_digest must prevent CompleteParity while still producing useful diffs.
	t.Run("source_digest_mismatch_prevents_complete_parity", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Source = "src-a"
		after := makeReport(10, "id-1")
		after.Run.Source = "src-b"
		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.CompleteParity() {
			t.Fatalf("unequal source_digest must not claim CompleteParity: %+v", diff)
		}
		if !strings.Contains(strings.Join(diff.ObservedLimitations, "; "), "source_digest mismatch") {
			t.Fatalf("expected source_digest mismatch in ObservedLimitations, got %v", diff.ObservedLimitations)
		}
		// With an actual finding diff, Added/Lost are still computed alongside the source_digest limitation.
		afterDiff := makeReport(10, "id-2")
		afterDiff.Run.Source = "src-b"
		diff2, err := compareScans(before, afterDiff)
		if err != nil {
			t.Fatal(err)
		}
		if len(diff2.Added) != 1 || len(diff2.Lost) != 1 || diff2.CompleteParity() {
			t.Fatalf("expected Added=1 Lost=1 and CompleteParity=false, got %+v", diff2)
		}
	})

	// Per-language and unknown breakdown swaps at constant totals must prevent parity.
	t.Run("language_and_unknown_breakdown_swaps_at_constant_totals", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.Files = 2
		before.Run.Languages = map[string]int{"go": 2}
		before.Run.Unknown = 2
		before.Run.Unknowns = engine.UnknownSummary{
			Extents: map[string]int{"expression": 2},
			Causes:  map[string]int{"unresolved_call": 2},
		}
		after := makeReport(10, "id-1")
		after.Run.Files = 2
		after.Run.Languages = map[string]int{"go": 1, "py": 1}
		after.Run.Unknown = 2
		after.Run.Unknowns = engine.UnknownSummary{
			Extents: map[string]int{"expression": 1, "declaration": 1},
			Causes:  map[string]int{"unresolved_call": 1, "unmodeled_construct": 1},
		}
		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if diff.CompleteParity() || diff.Empty() || diff.Status() != "diff" {
			t.Fatalf("breakdown swap at constant totals must report diff, got %+v", diff)
		}
		if len(diff.LanguagesChanged) != 2 || len(diff.UnknownExtentsChanged) != 2 || len(diff.UnknownCausesChanged) != 2 {
			t.Fatalf("expected breakdown diffs, got langs=%v extents=%v causes=%v",
				diff.LanguagesChanged, diff.UnknownExtentsChanged, diff.UnknownCausesChanged)
		}
	})

	// --limit truncation (OmittedGroups > 0) must mark Incomplete even when identical on both sides.
	t.Run("limit_truncation_never_claims_parity", func(t *testing.T) {
		before := makeReport(10, "id-1")
		before.Run.OmittedGroups = 2
		after := makeReport(10, "id-1")
		after.Run.OmittedGroups = 2
		diff, err := compareScans(before, after)
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Incomplete || diff.CompleteParity() || diff.PartialParity() || diff.Status() != "incomplete" {
			t.Fatalf("--limit truncated reports must be incomplete, got status=%s %+v", diff.Status(), diff)
		}
		joined := strings.Join(diff.IncompleteReasons, "; ")
		if !strings.Contains(joined, "--limit") {
			t.Fatalf("expected --limit in IncompleteReasons, got %v", diff.IncompleteReasons)
		}
		raw, err := json.Marshal(diff)
		if err != nil {
			t.Fatal(err)
		}
		var flat map[string]any
		if err := json.Unmarshal(raw, &flat); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"files_before", "support_before", "checks_before", "omitted_groups_before"} {
			if _, ok := flat[key]; !ok {
				t.Fatalf("expected flat JSON key %q in marshaled Diff: %s", key, string(raw))
			}
		}
	})
}

func TestScanRealFixtureIsolatedFromInheritedGitEnv(t *testing.T) {
	files := map[string]string{
		"test_target.py": "def test_always_true():\n    assert True\n",
	}
	testgit.IsolateProcess(t)
	controlRep, _ := scanRealFixture(t, files, nil)
	if len(controlRep.Groups) != 1 || controlRep.Groups[0].Declaration.Path != "test_target.py" || controlRep.Groups[0].Test != "test_always_true" || len(controlRep.Groups[0].Findings) == 0 {
		t.Fatalf("clean control expected finding for test_target.py::test_always_true, got %+v", controlRep.Groups)
	}
	wantFindingID := controlRep.Groups[0].Findings[0].ID
	wantRuleID := controlRep.Groups[0].Findings[0].Rule.ID
	if wantFindingID == "" || wantRuleID == "" {
		t.Fatalf("clean control missing finding/rule identity: %+v", controlRep.Groups[0].Findings[0])
	}

	// Build a distinct foreign scratch repo containing the SAME relative path
	// with different contents (a decoy test name) so misrouting is observable.
	foreign := t.TempDir()
	testgit.Run(t, foreign, "init", "-q")
	if err := os.WriteFile(filepath.Join(foreign, "test_target.py"), []byte("def test_foreign_decoy():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, foreign, "add", ".")
	testgit.Run(t, foreign, "commit", "-qm", "foreign")

	testgit.IsolateProcess(t)
	t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
	t.Setenv("GIT_WORK_TREE", foreign)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))

	isolatedRep, _ := scanRealFixture(t, files, nil)
	if len(isolatedRep.Groups) != 1 {
		t.Fatalf("isolated scanRealFixture groups = %d (%+v), want 1", len(isolatedRep.Groups), isolatedRep.Groups)
	}
	g := isolatedRep.Groups[0]
	if g.Declaration.Path != "test_target.py" || g.Test != "test_always_true" || len(g.Findings) == 0 || g.Findings[0].ID != wantFindingID || g.Findings[0].Rule.ID != wantRuleID {
		t.Fatalf("isolated scanRealFixture group = %+v, want path=test_target.py test=test_always_true finding_id=%q rule_id=%q", g, wantFindingID, wantRuleID)
	}
}
