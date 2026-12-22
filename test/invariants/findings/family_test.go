package findings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/findings"
)

func makeReport(test string, items ...struct{ id, ruleID, scope string }) engine.Report {
	var rep engine.Report
	if len(items) == 0 {
		return rep
	}
	g := &engine.Group{Test: test}
	for _, it := range items {
		g.Findings = append(g.Findings, engine.Finding{
			ID:   it.id,
			Rule: query.Rule{ID: it.ruleID, Scope: it.scope},
		})
	}
	rep.Groups = append(rep.Groups, g)
	return rep
}

func TestFindingsFamilyInvariantsExist(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"renaming-and-formatting-preserve-findings",
		"locality-of-unrelated-tests",
		"workers-one-and-six-agree",
		"changed-is-subset-of-full",
		"unresolved-declaration-withholds-closed-check-findings",
		"witness-replay-validates-admitting-candidates",
	} {
		_ = snibtest.Rule(t, findings.Family, name)
	}
}

func TestWitnessCandidateValidation(t *testing.T) {
	t.Parallel()
	forbidden := []any{float64(1), float64(2)}
	for _, valid := range []string{`""`, `0`, `false`, `[]`, `{}`} {
		if err := findings.CheckWitnessCandidateNotNullAndNot(valid, forbidden); err != nil {
			t.Errorf("valid candidate %s rejected: %v", valid, err)
		}
	}
	for _, invalid := range []string{``, `not-json`, `[1,`, `null`, `[1, 2]`, `[1,2]`} {
		if err := findings.CheckWitnessCandidateNotNullAndNot(invalid, forbidden); err == nil {
			t.Errorf("invalid candidate %q should have been rejected", invalid)
		}
	}
}

func TestFindingsFailsOnMissingAnchor(t *testing.T) {
	t.Parallel()
	c := snibtest.Fixture(t, invariants.Layout, "", map[string]string{
		"internal/engine/other.go": "package engine\n\nfunc Other() {}\n",
	})
	defer c.Close()
	rule := snibtest.Bare(snibtest.Rule(t, findings.Family, "renaming-and-formatting-preserve-findings"))
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.MissesAnchor, 0)
}

func TestFindingsSeededViolationMoveFormatAndNameSensitiveRule(t *testing.T) {
	t.Parallel()

	// Exercise an actual source transformation path (base -> moved/formatted -> renamed)
	// through a seeded name-sensitive scanner that keys on local identifier "items".
	baseSrc := "package sample\nfunc TestAlwaysPasses() { items := []int{}; _ = items }\n"
	movedSrc := "package sample\nfunc spacer() {}\n\nfunc TestAlwaysPasses() {\n\titems := []int{}\n\t_ = items\n}\n"
	renamedSrc := strings.ReplaceAll(baseSrc, "items", "records")

	writeTemp := func(src string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sample_test.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dirBase := writeTemp(baseSrc)
	dirMoved := writeTemp(movedSrc)
	dirRenamed := writeTemp(renamedSrc)

	// Name-sensitive scanner: fires SEED_NAME_SENSITIVE only when source contains "items".
	nameSensitiveScan := func(dir string) engine.Report {
		raw, err := os.ReadFile(filepath.Join(dir, "sample_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		items := []struct{ id, ruleID, scope string }{
			{"id-structural", "T621", "test"},
		}
		if strings.Contains(string(raw), "items") {
			items = append(items, struct{ id, ruleID, scope string }{"id-name", "SEED_NAME_SENSITIVE", "test"})
		}
		return makeReport("TestAlwaysPasses", items...)
	}

	// Name-invariant control scanner passes CheckMoveFormatAndRename.
	invariantScan := func(dir string) engine.Report {
		raw, err := os.ReadFile(filepath.Join(dir, "sample_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		id := "id-structural"
		if strings.Contains(string(raw), "records") {
			id = "id-structural-renamed"
		}
		return makeReport("TestAlwaysPasses", struct{ id, ruleID, scope string }{id, "T621", "test"})
	}

	if errs := findings.CheckMoveFormatAndRename(invariantScan(dirBase), invariantScan(dirMoved), invariantScan(dirRenamed)); len(errs) != 0 {
		t.Fatalf("expected name-invariant scanner to pass, got %v", errs)
	}
	if errs := findings.CheckMoveFormatAndRename(nameSensitiveScan(dirBase), nameSensitiveScan(dirMoved), nameSensitiveScan(dirRenamed)); len(errs) == 0 {
		t.Fatal("expected seeded name-sensitive scanner to fail CheckMoveFormatAndRename")
	}

	// Seeded movement ID drift fails.
	base := invariantScan(dirBase)
	movedDriftedID := makeReport("TestAlwaysPasses", struct{ id, ruleID, scope string }{"id-drifted", "T621", "test"})
	if errs := findings.CheckMoveFormatAndRename(base, movedDriftedID, invariantScan(dirRenamed)); len(errs) == 0 {
		t.Fatal("expected seeded movement ID drift to fail")
	}

	// Seeded empty Finding.ID fails closed.
	emptyID := makeReport("TestAlwaysPasses", struct{ id, ruleID, scope string }{"", "T621", "test"})
	if errs := findings.CheckMoveFormatAndRename(emptyID, emptyID, emptyID); len(errs) == 0 {
		t.Fatal("expected empty Finding.ID to fail closed")
	}

	// Seeded multiplicity drift (1x -> 2x) fails.
	renamedDuplicate := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-2", "T621", "test"},
	)
	if errs := findings.CheckMoveFormatAndRename(base, invariantScan(dirMoved), renamedDuplicate); len(errs) == 0 {
		t.Fatal("expected seeded multiplicity drift to fail")
	}
}

func TestFindingsSeededViolationLocalityBothDirections(t *testing.T) {
	t.Parallel()

	base := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)

	withUnrelatedValid := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)
	withUnrelatedValid.Groups = append(withUnrelatedValid.Groups, &engine.Group{
		Test: "TestOther",
		Findings: []engine.Finding{{
			ID:   "other-id",
			Rule: query.Rule{ID: "T405", Scope: "test"},
		}},
	})
	if errs := findings.CheckLocalityBothDirections(base, withUnrelatedValid, "TestAlwaysPasses"); len(errs) != 0 {
		t.Fatalf("expected valid locality control to pass, got %v", errs)
	}

	withSpurious := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-spurious", "T405", "test"},
	)
	if errs := findings.CheckLocalityBothDirections(base, withSpurious, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded spurious finding on original test to fail bidirectional locality")
	}

	withSwappedID := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-swapped", "T621", "test"},
	)
	if errs := findings.CheckLocalityBothDirections(base, withSwappedID, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded swapped identity on original test to fail bidirectional locality")
	}

	withDropped := makeReport("TestAlwaysPasses")
	if errs := findings.CheckLocalityBothDirections(base, withDropped, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded dropped finding on original test to fail bidirectional locality")
	}

	withEmptyID := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"", "T621", "test"},
	)
	if errs := findings.CheckLocalityBothDirections(withEmptyID, withEmptyID, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected empty Finding.ID to fail bidirectional locality")
	}
}

func TestFindingsSeededViolationChangedSubset(t *testing.T) {
	t.Parallel()

	full := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
	)
	full.Groups = append(full.Groups, &engine.Group{
		Test: "test_untouched_weak",
		Findings: []engine.Finding{{
			ID:   "id-untouched",
			Rule: query.Rule{ID: "T405", Scope: "test"},
		}},
	})
	changedWithChangeOnly := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
		struct{ id, ruleID, scope string }{"id-501", "T501", "change"},
	)
	quietEmpty := makeReport("test_edited")

	if errs := findings.CheckChangedSubset(full, changedWithChangeOnly, quietEmpty, "test_edited", "T405"); len(errs) != 0 {
		t.Fatalf("expected valid changed-subset control to pass, got %v", errs)
	}

	// Seeded violation 1: empty --changed result on a finding-bearing edit fails.
	if errs := findings.CheckChangedSubset(full, quietEmpty, quietEmpty, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected empty --changed result on finding-bearing edit to fail")
	}

	// Seeded violation 2: swapped attribution (--changed reports ONLY untouched declaration, not editedTest) fails.
	changedSwappedAttribution := makeReport("test_untouched_weak",
		struct{ id, ruleID, scope string }{"id-untouched", "T405", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedSwappedAttribution, quietEmpty, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected swapped attribution (untouched declaration leaked into --changed) to fail")
	}

	// Seeded violation 3: different finding (T408) on editedTest without expected T405 fails.
	fullWithOther := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-408", "T408", "test"},
	)
	changedWrongRule := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-408", "T408", "test"},
	)
	if errs := findings.CheckChangedSubset(fullWithOther, changedWrongRule, quietEmpty, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected different finding (T408) on editedTest without expected T405 to fail")
	}

	// Seeded violation 4: non-subset non-change finding in --changed fails.
	changedSpurious := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
		struct{ id, ruleID, scope string }{"id-ghost", "T408", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedSpurious, quietEmpty, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected non-subset non-change finding in --changed to fail")
	}

	// Seeded violation 5: quiet control edit produces a finding in --changed fails.
	quietNoisy := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-noisy", "T405", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedWithChangeOnly, quietNoisy, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected non-empty quiet control in --changed to fail")
	}

	// Seeded violation 6: empty Finding.ID fails closed.
	changedEmptyID := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"", "T405", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedEmptyID, quietEmpty, "test_edited", "T405"); len(errs) == 0 {
		t.Fatal("expected empty Finding.ID in --changed to fail closed")
	}
}
