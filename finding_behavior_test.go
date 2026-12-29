package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const sampleWeakGoTest = `package sample

import "testing"

func TestAlwaysPasses(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`

const sampleMovedFormattedGoTest = `package sample

import "testing"

// helperSpacer shifts declaration line numbers without changing behavior.
func helperSpacer(n int) int {
	return n + 1
}

func TestAlwaysPasses(t *testing.T) {
	// formatted with extra whitespace
	items := []int{}

	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`

const sampleRenamedGoTest = `package sample

import "testing"

func TestAlwaysPasses(t *testing.T) {
	records := []int{}

	for _, rec := range records {
		if rec != 1 {
			t.Fatalf("got %d", rec)
		}
	}
}
`

const sampleWithUnrelatedGoTest = sampleWeakGoTest + `
func TestOther(t *testing.T) {
	got := compute(2)
	if got != 4 {
		t.Fatalf("got %d, want 4", got)
	}
}

func compute(n int) int { return n * 2 }
`

const sampleWeakPyTest = `def compute():
    return [1, 2]

def test_always_passes():
    x = compute()
    assert True
`

const sampleMovedFormattedPyTest = `def helper_spacer():
    return 99

def compute():
    return [1, 2]


# moved downward and reformatted
def test_always_passes():
    x = compute()

    assert True
`

const sampleRenamedPyTest = `def compute():
    return [1, 2]

def test_always_passes():
    result = compute()
    assert True
`

const sampleWithUnrelatedPyTest = sampleWeakPyTest + `
def test_other():
    got = compute()
    assert got == [1, 2]
`

const sampleChangedBasePy = `def compute(n):
    return n * 2

def test_untouched_weak():
    x = compute(1)
    assert True

def test_edited():
    got = compute(2)
    assert got == 4
`

const sampleChangedWeakenedPy = `def compute(n):
    return n * 2

def test_untouched_weak():
    x = compute(1)
    assert True

def test_edited():
    got = compute(2)
    assert True
`

const sampleChangedQuietControlPy = `def compute(n):
    return n * 2

def test_untouched_weak():
    x = compute(1)
    assert True

def test_edited():
    got = compute(3)
    assert got == 6
`

const sampleProdPy = `def compute_list(n):
    return [n, n + 1]
`

// sampleTautologyControlPy is a minimal single-test fixture whose finding rule
// identifies the bundled tautology rule without hardcoding a detector ID in Go.
const sampleTautologyControlPy = `def test_tautology_control():
    assert True
`

// sampleResolvedDependentControlPy is the resolved twin of
// test_unresolved_suppresses_dependent_claim (without missing_helper(x)) proving
// that the size-only dependent claim actually fires when observations on x are closed.
const sampleResolvedDependentControlPy = `from prod import compute_list

def test_resolved_fires_dependent_claim():
    x = compute_list(1)
    assert len(x) == 2
`

const sampleUnresolvedDependentPy = `from prod import compute_list

def test_unresolved_suppresses_dependent_claim():
    x = compute_list(1)
    missing_helper(x)
    assert len(x) == 2

def test_unresolved_preserves_local_tautology():
    x = compute_list(1)
    missing_helper(x)
    assert (1, "message")
`

func TestFindingBehavior(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	t.Run("renaming-and-formatting-preserve-findings", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)
		cases := []struct {
			name    string
			file    string
			base    string
			moved   string
			renamed string
		}{
			{"go", "sample_test.go", sampleWeakGoTest, sampleMovedFormattedGoTest, sampleRenamedGoTest},
			{"py", "test_sample.py", sampleWeakPyTest, sampleMovedFormattedPyTest, sampleRenamedPyTest},
		}
		if len(cases) == 0 {
			t.Fatal("empty selection:", "surfaces exercised for move/format/rename")
		}
		for _, tc := range cases {
			dirBase := initGitFixture(t, map[string]string{tc.file: tc.base})
			dirMoved := initGitFixture(t, map[string]string{tc.file: tc.moved})
			dirRenamed := initGitFixture(t, map[string]string{tc.file: tc.renamed})
			for _, msg := range CheckMoveFormatAndRename(scan(dirBase), scan(dirMoved), scan(dirRenamed)) {
				t.Errorf("%s: %s", tc.name, msg)
			}
		}
	})
	t.Run("locality-of-unrelated-tests", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)
		cases := []struct {
			name       string
			file       string
			base       string
			withOther  string
			targetTest string
		}{
			{"go", "sample_test.go", sampleWeakGoTest, sampleWithUnrelatedGoTest, "TestAlwaysPasses"},
			{"py", "test_sample.py", sampleWeakPyTest, sampleWithUnrelatedPyTest, "test_always_passes"},
		}
		if len(cases) == 0 {
			t.Fatal("empty selection:", "surfaces exercised for bidirectional locality")
		}
		for _, tc := range cases {
			dirA := initGitFixture(t, map[string]string{tc.file: tc.base})
			dirB := initGitFixture(t, map[string]string{tc.file: tc.withOther})
			for _, msg := range CheckLocalityBothDirections(scan(dirA), scan(dirB), tc.targetTest) {
				t.Errorf("%s: %s", tc.name, msg)
			}
		}
	})
	t.Run("workers-one-and-six-agree", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)
		dir := initGitFixture(t, map[string]string{
			"a_test.go": sampleWeakGoTest,
			"b_test.go": sampleWithUnrelatedGoTest,
		})
		rep1 := scan(dir, "--workers", "1")
		rep6 := scan(dir, "--workers", "6")
		b1, err := json.Marshal(rep1.Groups)
		if err != nil {
			t.Fatal(err)
		}
		b6, err := json.Marshal(rep6.Groups)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep1.Groups) == 0 {
			t.Fatal("empty selection:", "finding groups with 1 worker")
		}
		if string(b1) != string(b6) {
			t.Errorf("--workers 1 and --workers 6 produced different groups")
		}
	})
	t.Run("changed-is-subset-of-full", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)

		// Derive the tautology rule ID from a minimal single-test fixture so
		// production Go does not hardcode bundled detector IDs.
		dirTaut := initGitFixture(t, map[string]string{"test_taut.py": sampleTautologyControlPy})
		tautRep := scan(dirTaut)
		var expectedRule string
		for _, g := range tautRep.Groups {
			for _, f := range g.Findings {
				expectedRule = f.Rule.ID
			}
		}
		if expectedRule == "" {
			t.Errorf("minimal tautology control produced no finding rule ID")
		}

		dirWeak := initGitFixture(t, map[string]string{"test_changed.py": sampleChangedBasePy})
		if err := os.WriteFile(filepath.Join(dirWeak, "test_changed.py"), []byte(sampleChangedWeakenedPy), 0o644); err != nil {
			t.Fatal(err)
		}
		fullRep := scan(dirWeak)
		changedRep := scan(dirWeak, "--changed", "HEAD")

		dirQuiet := initGitFixture(t, map[string]string{"test_changed.py": sampleChangedBasePy})
		if err := os.WriteFile(filepath.Join(dirQuiet, "test_changed.py"), []byte(sampleChangedQuietControlPy), 0o644); err != nil {
			t.Fatal(err)
		}
		quietChangedRep := scan(dirQuiet, "--changed", "HEAD")

		if len(fullRep.Groups) == 0 {
			t.Fatal("empty selection:", "full scan finding groups")
		}
		for _, msg := range CheckChangedSubset(fullRep, changedRep, quietChangedRep, "test_edited", expectedRule) {
			t.Errorf("%s", msg)
		}
	})
	t.Run("unresolved-declaration-withholds-closed-check-findings", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)

		// Resolved positive control: prove the dependent closed-observation claim
		// actually fires on the same size check when there is no unresolved helper call.
		dirCtrl := initGitFixture(t, map[string]string{
			"prod.py":      sampleProdPy,
			"test_ctrl.py": sampleResolvedDependentControlPy,
		})
		ctrlRep := scan(dirCtrl, "--severity", "low")
		if ctrlRep.Run.Tests != 1 || ctrlRep.Run.Unresolved != 0 {
			t.Errorf("resolved control expected 1 resolved test, got tests=%d unresolved=%d", ctrlRep.Run.Tests, ctrlRep.Run.Unresolved)
		}
		var dependentRules []string
		for _, g := range ctrlRep.Groups {
			if g.Test != "test_resolved_fires_dependent_claim" {
				continue
			}
			for _, f := range g.Findings {
				if f.Rule.ID != "" && !slices.Contains(dependentRules, f.Rule.ID) {
					dependentRules = append(dependentRules, f.Rule.ID)
				}
			}
		}
		if len(dependentRules) == 0 {
			t.Errorf("resolved control fired zero findings; dependent claim cannot be proved suppressed")
		}

		// Minimal local tautology control to identify the independently provable rule.
		dirTaut := initGitFixture(t, map[string]string{"test_taut.py": sampleTautologyControlPy})
		tautRep := scan(dirTaut)
		var localRule string
		for _, g := range tautRep.Groups {
			for _, f := range g.Findings {
				localRule = f.Rule.ID
			}
		}
		if localRule == "" {
			t.Errorf("minimal tautology control produced no finding rule ID")
		}

		// Isolated 2-test unresolved fixture: prove BOTH declarations are discovered
		// and BOTH are unresolved (Tests == 2 && Unresolved == 2).
		dir := initGitFixture(t, map[string]string{
			"prod.py":       sampleProdPy,
			"test_unres.py": sampleUnresolvedDependentPy,
		})
		rep := scan(dir, "--severity", "low")
		if rep.Run.Unresolved == 0 {
			t.Fatal("empty selection:", "unresolved test count")
		}
		if rep.Run.Tests != 2 || rep.Run.Unresolved != 2 {
			t.Errorf("unresolved fixture expected tests=2 unresolved=2, got tests=%d unresolved=%d", rep.Run.Tests, rep.Run.Unresolved)
		}

		// 1. Every dependent closed-observation claim that fired on the resolved
		// control must be withheld when an unresolved helper receives x.
		unresDepRules := FindingRuleMultiset(rep, "test_unresolved_suppresses_dependent_claim")
		for _, depRule := range dependentRules {
			if slices.Contains(unresDepRules, "test_unresolved_suppresses_dependent_claim|"+depRule) {
				t.Errorf("unresolved declaration emitted dependent closed-check claim %s", depRule)
			}
		}

		// 2. Independently provable local finding (assert True) must survive even
		// when the same declaration contains an unresolved call.
		localRules := FindingRuleMultiset(rep, "test_unresolved_preserves_local_tautology")
		if localRule != "" && !slices.Contains(localRules, "test_unresolved_preserves_local_tautology|"+localRule) {
			t.Errorf("independently provable local finding %s was suppressed on unresolved declaration (got %v)", localRule, localRules)
		}
	})
	t.Run("witness-replay-validates-admitting-candidates", func(t *testing.T) {
		t.Parallel()
		scan := binaryScanner(t, bin)
		posDir := initGitFixture(t, map[string]string{
			"prod.py":   sampleProdPy,
			"test_w.py": "from prod import compute_list\n\ndef test_presence_only():\n    x = compute_list(1)\n    assert x is not None\n",
		})
		posRep := scan(posDir, "--severity", "low")
		if posRep.Run.Tests != 1 || posRep.Run.Unresolved != 0 || posRep.Run.Checks != 1 {
			t.Errorf("presence-only fixture expected tests=1 unresolved=0 checks=1, got tests=%d unresolved=%d checks=%d",
				posRep.Run.Tests, posRep.Run.Unresolved, posRep.Run.Checks)
		}
		var validatedRules []string
		for _, g := range posRep.Groups {
			if g.Test != "test_presence_only" {
				continue
			}
			for _, f := range g.Findings {
				if f.Rule.Claim == "admits" && f.Witness != nil && f.Witness.Validated {
					if err := CheckWitnessCandidateNotNullAndNot(f.Witness.ValidatedValue, []any{float64(1), float64(2)}); err != nil {
						t.Errorf("validated witness %s invalid: %v", f.Rule.ID, err)
						continue
					}
					validatedRules = append(validatedRules, f.Rule.ID)
				}
			}
		}
		if len(validatedRules) == 0 {
			t.Errorf("presence-only test produced no admits finding with a validated counterexample witness")
		}

		// Control: adding an exact equality check (`assert x == [1, 2]`) contradicts
		// the validated candidate during witness replay. Verify the strengthened test
		// is still discovered and resolved with both checks before asserting clearance.
		ctrlDir := initGitFixture(t, map[string]string{
			"prod.py":   sampleProdPy,
			"test_w.py": "from prod import compute_list\n\ndef test_presence_with_exact():\n    x = compute_list(1)\n    assert x is not None\n    assert x == [1, 2]\n",
		})
		ctrlRep := scan(ctrlDir, "--severity", "low")
		if ctrlRep.Run.Tests != 1 || ctrlRep.Run.Unresolved != 0 || ctrlRep.Run.Checks != 2 {
			t.Errorf("strengthened control expected tests=1 unresolved=0 checks=2, got tests=%d unresolved=%d checks=%d",
				ctrlRep.Run.Tests, ctrlRep.Run.Unresolved, ctrlRep.Run.Checks)
		}
		ctrlRules := FindingRuleMultiset(ctrlRep, "test_presence_with_exact")
		for _, rid := range validatedRules {
			if slices.Contains(ctrlRules, "test_presence_with_exact|"+rid) {
				t.Errorf("witness replay failed to reject %s when an exact check contradicts the candidate", rid)
			}
		}
	})
}
