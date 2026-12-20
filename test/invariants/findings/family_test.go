package findings_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/findings"
)

func makeReport(test string, items ...struct{ id, ruleID, scope string }) findings.JSONReport {
	var rep findings.JSONReport
	if len(items) == 0 {
		return rep
	}
	g := findings.JSONGroup{Test: test}
	for _, it := range items {
		var f findings.JSONFinding
		f.ID = it.id
		f.Rule.ID = it.ruleID
		f.Rule.Scope = it.scope
		g.Findings = append(g.Findings, f)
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
	} {
		_ = snibtest.Rule(t, findings.Family, name)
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

	base := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)
	movedSameID := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)
	renamedValid := makeReport("TestAlwaysPasses",
		// Under existing identity contract, local variable rename may alter bindingKey-derived ID
		// while preserving exact (Test, RuleID) multiplicity.
		struct{ id, ruleID, scope string }{"id-1-renamed", "T621", "test"},
	)

	// Valid control passes.
	if errs := findings.CheckMoveFormatAndRename(base, movedSameID, renamedValid); len(errs) != 0 {
		t.Fatalf("expected valid move/format/rename to pass, got %v", errs)
	}

	// Seeded violation 1: name-sensitive rule fires on "items" in base, disappears when renamed to "records".
	baseWithNameSensitive := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-name", "SEED_NAME_SENSITIVE", "test"},
	)
	movedWithNameSensitive := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-name", "SEED_NAME_SENSITIVE", "test"},
	)
	errs := findings.CheckMoveFormatAndRename(baseWithNameSensitive, movedWithNameSensitive, renamedValid)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "consistent local rename") {
		t.Fatalf("expected seeded name-sensitive rule to fail rename check, got %v", errs)
	}

	// Seeded violation 2: moving a test shifts Finding.ID (identity instability).
	movedDriftedID := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-drifted", "T621", "test"},
	)
	errs = findings.CheckMoveFormatAndRename(base, movedDriftedID, renamedValid)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "move/format changed finding identities") {
		t.Fatalf("expected seeded movement ID drift to fail, got %v", errs)
	}

	// Seeded violation 3: multiplicity drift (1x -> 2x) on same rule ID.
	renamedDuplicate := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1-renamed", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-2-renamed", "T621", "test"},
	)
	errs = findings.CheckMoveFormatAndRename(base, movedSameID, renamedDuplicate)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "consistent local rename") {
		t.Fatalf("expected seeded multiplicity drift to fail, got %v", errs)
	}
}

func TestFindingsSeededViolationLocalityBothDirections(t *testing.T) {
	t.Parallel()

	base := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)

	// Valid control: unrelated test added (even with its own finding), original test identical.
	withUnrelatedValid := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
	)
	withUnrelatedValid.Groups = append(withUnrelatedValid.Groups, findings.JSONGroup{
		Test: "TestOther",
		Findings: []findings.JSONFinding{{ID: "other-id", Rule: struct {
			ID    string `json:"id"`
			Scope string `json:"scope"`
			Claim string `json:"claim"`
		}{ID: "T405", Scope: "test"}}},
	})
	if errs := findings.CheckLocalityBothDirections(base, withUnrelatedValid, "TestAlwaysPasses"); len(errs) != 0 {
		t.Fatalf("expected valid locality control to pass, got %v", errs)
	}

	// Seeded violation 1: new spurious finding appears on original test.
	withSpurious := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-1", "T621", "test"},
		struct{ id, ruleID, scope string }{"id-spurious", "T405", "test"},
	)
	if errs := findings.CheckLocalityBothDirections(base, withSpurious, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded spurious finding on original test to fail bidirectional locality")
	}

	// Seeded violation 2: swapped Finding.ID on original test (same Rule.ID).
	withSwappedID := makeReport("TestAlwaysPasses",
		struct{ id, ruleID, scope string }{"id-swapped", "T621", "test"},
	)
	if errs := findings.CheckLocalityBothDirections(base, withSwappedID, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded swapped identity on original test to fail bidirectional locality")
	}

	// Seeded violation 3: dropped finding on original test.
	withDropped := makeReport("TestAlwaysPasses")
	if errs := findings.CheckLocalityBothDirections(base, withDropped, "TestAlwaysPasses"); len(errs) == 0 {
		t.Fatal("expected seeded dropped finding on original test to fail bidirectional locality")
	}
}

func TestFindingsSeededViolationChangedSubset(t *testing.T) {
	t.Parallel()

	full := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
	)
	changedWithChangeOnly := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
		struct{ id, ruleID, scope string }{"id-501", "T501", "change"},
	)
	quietEmpty := makeReport("test_edited")

	// Valid control: shared non-change finding matches full scan + change-only rule distinguished + quiet control empty.
	if errs := findings.CheckChangedSubset(full, changedWithChangeOnly, quietEmpty, "test_edited"); len(errs) != 0 {
		t.Fatalf("expected valid changed-subset control to pass, got %v", errs)
	}

	// Seeded violation 1: empty --changed result on a finding-bearing edit MUST FAIL.
	if errs := findings.CheckChangedSubset(full, quietEmpty, quietEmpty, "test_edited"); len(errs) == 0 {
		t.Fatal("expected empty --changed result on finding-bearing edit to fail")
	}

	// Seeded violation 2: non-change finding in --changed absent from full scan (or mismatched ID) MUST FAIL.
	changedSpurious := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-405", "T405", "test"},
		struct{ id, ruleID, scope string }{"id-ghost", "T408", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedSpurious, quietEmpty, "test_edited"); len(errs) == 0 {
		t.Fatal("expected non-subset non-change finding in --changed to fail")
	}

	// Seeded violation 3: quiet control edit produces a finding in --changed MUST FAIL.
	quietNoisy := makeReport("test_edited",
		struct{ id, ruleID, scope string }{"id-noisy", "T405", "test"},
	)
	if errs := findings.CheckChangedSubset(full, changedWithChangeOnly, quietNoisy, "test_edited"); len(errs) == 0 {
		t.Fatal("expected non-empty quiet control in --changed to fail")
	}
}
