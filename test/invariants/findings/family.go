// Package findings holds metamorphic and relational invariants over thinmint
// scan findings on inert repositories.
package findings

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// ScanFunc runs a scan over repoDir with extraArgs and returns its decoded engine.Report.
type ScanFunc func(repoDir string, extraArgs ...string) engine.Report

func initGitFixture(r *invariants.Run, files map[string]string) string {
	dir, err := os.MkdirTemp(r.Scratch(), "fixture-repo-")
	r.Must(err)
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
			r.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		r.Must(os.MkdirAll(filepath.Dir(full), 0o755))
		r.Must(os.WriteFile(full, []byte(body), 0o644))
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

func binaryScanner(r *invariants.Run, bin string) ScanFunc {
	return func(repoDir string, extraArgs ...string) engine.Report {
		args := append([]string{"scan", "--format", "json"}, extraArgs...)
		cmd := exec.Command(bin, args...)
		cmd.Dir = repoDir
		out, err := cmd.Output()
		if err != nil {
			r.Fatalf("thinmint %v: %v", args, err)
		}
		var rep engine.Report
		r.Must(json.Unmarshal(out, &rep))
		return rep
	}
}

// FindingIdentityMultiset returns the sorted multiset of "Test|RuleID|FindingID"
// entries, optionally restricted to testName and/or excluding change-scoped rules.
func FindingIdentityMultiset(rep engine.Report, testName string, excludeChangeScope bool) []string {
	var out []string
	for _, g := range rep.Groups {
		if testName != "" && g.Test != testName {
			continue
		}
		for _, f := range g.Findings {
			if excludeChangeScope && f.Rule.Scope == "change" {
				continue
			}
			out = append(out, fmt.Sprintf("%s|%s|%s", g.Test, f.Rule.ID, f.ID))
		}
	}
	slices.Sort(out)
	return out
}

// FindingRuleMultiset returns the sorted multiset of "Test|RuleID" entries,
// preserving exact multiplicity while abstracting local binding spellings.
func FindingRuleMultiset(rep engine.Report, testName string) []string {
	var out []string
	for _, g := range rep.Groups {
		if testName != "" && g.Test != testName {
			continue
		}
		for _, f := range g.Findings {
			out = append(out, fmt.Sprintf("%s|%s", g.Test, f.Rule.ID))
		}
	}
	slices.Sort(out)
	return out
}

// CheckWitnessCandidateNotNullAndNot decodes a witness candidate as a typed
// JSON value, rejecting malformed evidence, null/None values that violate
// presence constraints, and values equal to forbidden (regardless of whitespace).
func CheckWitnessCandidateNotNullAndNot(raw string, forbidden any) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("empty witness candidate")
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return fmt.Errorf("malformed non-JSON candidate %q: %w", trimmed, err)
	}
	if decoded == nil {
		return fmt.Errorf("candidate %q is null/None", trimmed)
	}
	if reflect.DeepEqual(decoded, forbidden) {
		return fmt.Errorf("candidate %q equals forbidden true value %v", trimmed, forbidden)
	}
	return nil
}

// CheckNonEmptyFindingIDs fails closed if any finding in rep has an empty ID.
func CheckNonEmptyFindingIDs(rep engine.Report) []string {
	var errs []string
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.ID == "" {
				errs = append(errs, fmt.Sprintf("finding for %s|%s has empty ID", g.Test, f.Rule.ID))
			}
		}
	}
	return errs
}

// CheckMoveFormatAndRename verifies:
//   - Every finding carries a non-empty ID.
//   - Moving and reformatting a test preserves exact finding identity and multiplicity.
//   - Consistently renaming local identifiers (without changing resolution) preserves
//     exact (Test, RuleID) multiplicity under the existing identity contract.
func CheckMoveFormatAndRename(base, movedFormatted, renamed engine.Report) []string {
	var errs []string
	errs = append(errs, CheckNonEmptyFindingIDs(base)...)
	errs = append(errs, CheckNonEmptyFindingIDs(movedFormatted)...)
	errs = append(errs, CheckNonEmptyFindingIDs(renamed)...)
	baseIDs := FindingIdentityMultiset(base, "", false)
	movedIDs := FindingIdentityMultiset(movedFormatted, "", false)
	if len(baseIDs) == 0 {
		errs = append(errs, "base report produced zero findings")
	}
	if !slices.Equal(baseIDs, movedIDs) {
		errs = append(errs, fmt.Sprintf("move/format changed finding identities or multiplicity: %v vs %v", baseIDs, movedIDs))
	}
	baseRules := FindingRuleMultiset(base, "")
	renamedRules := FindingRuleMultiset(renamed, "")
	if !slices.Equal(baseRules, renamedRules) {
		errs = append(errs, fmt.Sprintf("consistent local rename changed findings or multiplicity: %v vs %v", baseRules, renamedRules))
	}
	return errs
}

// CheckLocalityBothDirections verifies that adding an unrelated test neither drops,
// adds, duplicates, nor swaps any finding identity on targetTest, and all IDs are non-empty.
func CheckLocalityBothDirections(base, withUnrelated engine.Report, targetTest string) []string {
	var errs []string
	errs = append(errs, CheckNonEmptyFindingIDs(base)...)
	errs = append(errs, CheckNonEmptyFindingIDs(withUnrelated)...)
	baseIDs := FindingIdentityMultiset(base, targetTest, false)
	afterIDs := FindingIdentityMultiset(withUnrelated, targetTest, false)
	if len(baseIDs) == 0 {
		errs = append(errs, fmt.Sprintf("base report produced zero findings for %s", targetTest))
	}
	if !slices.Equal(baseIDs, afterIDs) {
		errs = append(errs, fmt.Sprintf("locality violated on %s (both directions): base=%v after=%v", targetTest, baseIDs, afterIDs))
	}
	return errs
}

// CheckChangedSubset verifies that:
//   - Every finding carries a non-empty ID.
//   - A finding-bearing edit produces the expectedRule non-change finding attributed to editedTest.
//   - No findings leak from unrelated/untouched declarations into --changed.
//   - Every non-change finding in --changed appears in the full scan with identical
//     (Test, RuleID, FindingID) and multiplicity <= full scan multiplicity.
//   - Change-scoped rules (scope == "change") are distinguished from full-scan findings.
//   - A quiet (non-weakening) edit produces zero findings in --changed.
func CheckChangedSubset(full, changed, quietChanged engine.Report, editedTest, expectedRule string) []string {
	var errs []string
	errs = append(errs, CheckNonEmptyFindingIDs(full)...)
	errs = append(errs, CheckNonEmptyFindingIDs(changed)...)
	errs = append(errs, CheckNonEmptyFindingIDs(quietChanged)...)
	fullNonChange := FindingIdentityMultiset(full, "", true)
	changedNonChange := FindingIdentityMultiset(changed, "", true)
	editedChangedNonChange := FindingIdentityMultiset(changed, editedTest, true)
	if len(fullNonChange) == 0 {
		errs = append(errs, "full scan produced zero findings on finding-bearing edit")
	}
	if len(editedChangedNonChange) == 0 {
		errs = append(errs, fmt.Sprintf("--changed scan produced zero non-change findings attributed to %s", editedTest))
	}
	if expectedRule != "" && !slices.Contains(FindingRuleMultiset(changed, editedTest), editedTest+"|"+expectedRule) {
		errs = append(errs, fmt.Sprintf("--changed scan did not emit expected rule %s on %s", expectedRule, editedTest))
	}
	for _, g := range changed.Groups {
		if g.Test != editedTest && len(g.Findings) > 0 {
			errs = append(errs, fmt.Sprintf("--changed leaked findings from untouched declaration %s", g.Test))
		}
	}
	fullCounts := map[string]int{}
	for _, k := range fullNonChange {
		fullCounts[k]++
	}
	changedCounts := map[string]int{}
	for _, k := range changedNonChange {
		changedCounts[k]++
	}
	for k, n := range changedCounts {
		if n > fullCounts[k] {
			errs = append(errs, fmt.Sprintf("--changed reported %s (%dx) exceeding full scan (%dx)", k, n, fullCounts[k]))
		}
	}
	if quietIDs := FindingIdentityMultiset(quietChanged, "", false); len(quietIDs) > 0 {
		errs = append(errs, fmt.Sprintf("quiet control edit unexpectedly reported findings in --changed: %v", quietIDs))
	}
	return errs
}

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
    if n > 0:
        return [1, 2]
    return [3, 4]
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
    assert True
`

// Family is the behavioral finding-relations invariant table.
var Family = invariants.Family{
	Name: "findings",
	Invariants: []invariants.Invariant{
		{
			Name:  "renaming-and-formatting-preserve-findings",
			Claim: "Renaming and formatting preserve the findings that describe the same behavior.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))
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
				r.Expect(len(cases), "surfaces exercised for move/format/rename")
				for _, tc := range cases {
					dirBase := initGitFixture(r, map[string]string{tc.file: tc.base})
					dirMoved := initGitFixture(r, map[string]string{tc.file: tc.moved})
					dirRenamed := initGitFixture(r, map[string]string{tc.file: tc.renamed})
					for _, msg := range CheckMoveFormatAndRename(scan(dirBase), scan(dirMoved), scan(dirRenamed)) {
						r.Report("%s: %s", tc.name, msg)
					}
				}
			},
		},
		{
			Name:  "locality-of-unrelated-tests",
			Claim: "Adding an unrelated test cannot change another test's findings.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))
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
				r.Expect(len(cases), "surfaces exercised for bidirectional locality")
				for _, tc := range cases {
					dirA := initGitFixture(r, map[string]string{tc.file: tc.base})
					dirB := initGitFixture(r, map[string]string{tc.file: tc.withOther})
					for _, msg := range CheckLocalityBothDirections(scan(dirA), scan(dirB), tc.targetTest) {
						r.Report("%s: %s", tc.name, msg)
					}
				}
			},
		},
		{
			Name:  "workers-one-and-six-agree",
			Claim: "Changing worker count cannot change findings or their ordering.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))
				dir := initGitFixture(r, map[string]string{
					"a_test.go": sampleWeakGoTest,
					"b_test.go": sampleWithUnrelatedGoTest,
				})
				rep1 := scan(dir, "--workers", "1")
				rep6 := scan(dir, "--workers", "6")
				b1, err := json.Marshal(rep1.Groups)
				r.Must(err)
				b6, err := json.Marshal(rep6.Groups)
				r.Must(err)
				r.Expect(len(rep1.Groups), "finding groups with 1 worker")
				if string(b1) != string(b6) {
					r.Report("--workers 1 and --workers 6 produced different groups")
				}
			},
		},
		{
			Name:  "changed-is-subset-of-full",
			Claim: "Changed-file findings must agree with the corresponding full scan.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))

				// Derive the tautology rule ID from a minimal single-test fixture so
				// production Go does not hardcode bundled detector IDs.
				dirTaut := initGitFixture(r, map[string]string{"test_taut.py": sampleTautologyControlPy})
				tautRep := scan(dirTaut)
				var expectedRule string
				for _, g := range tautRep.Groups {
					for _, f := range g.Findings {
						expectedRule = f.Rule.ID
					}
				}
				if expectedRule == "" {
					r.Report("minimal tautology control produced no finding rule ID")
				}

				dirWeak := initGitFixture(r, map[string]string{"test_changed.py": sampleChangedBasePy})
				r.Must(os.WriteFile(filepath.Join(dirWeak, "test_changed.py"), []byte(sampleChangedWeakenedPy), 0o644))
				fullRep := scan(dirWeak)
				changedRep := scan(dirWeak, "--changed", "HEAD")

				dirQuiet := initGitFixture(r, map[string]string{"test_changed.py": sampleChangedBasePy})
				r.Must(os.WriteFile(filepath.Join(dirQuiet, "test_changed.py"), []byte(sampleChangedQuietControlPy), 0o644))
				quietChangedRep := scan(dirQuiet, "--changed", "HEAD")

				r.Expect(len(fullRep.Groups), "full scan finding groups")
				for _, msg := range CheckChangedSubset(fullRep, changedRep, quietChangedRep, "test_edited", expectedRule) {
					r.Report("%s", msg)
				}
			},
		},
		{
			Name:  "unresolved-declaration-withholds-closed-check-findings",
			Claim: "An unresolved declaration prevents findings based on a complete set of checks.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))

				// Resolved positive control: prove the dependent closed-observation claim
				// actually fires on the same size check when there is no unresolved helper call.
				dirCtrl := initGitFixture(r, map[string]string{
					"prod.py":      sampleProdPy,
					"test_ctrl.py": sampleResolvedDependentControlPy,
				})
				ctrlRep := scan(dirCtrl)
				if ctrlRep.Run.Tests != 1 || ctrlRep.Run.Unresolved != 0 {
					r.Report("resolved control expected 1 resolved test, got tests=%d unresolved=%d", ctrlRep.Run.Tests, ctrlRep.Run.Unresolved)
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
					r.Report("resolved control fired zero findings; dependent claim cannot be proved suppressed")
				}

				// Minimal local tautology control to identify the independently provable rule.
				dirTaut := initGitFixture(r, map[string]string{"test_taut.py": sampleTautologyControlPy})
				tautRep := scan(dirTaut)
				var localRule string
				for _, g := range tautRep.Groups {
					for _, f := range g.Findings {
						localRule = f.Rule.ID
					}
				}
				if localRule == "" {
					r.Report("minimal tautology control produced no finding rule ID")
				}

				// Isolated 2-test unresolved fixture: prove BOTH declarations are discovered
				// and BOTH are unresolved (Tests == 2 && Unresolved == 2).
				dir := initGitFixture(r, map[string]string{
					"prod.py":       sampleProdPy,
					"test_unres.py": sampleUnresolvedDependentPy,
				})
				rep := scan(dir)
				r.Expect(rep.Run.Unresolved, "unresolved test count")
				if rep.Run.Tests != 2 || rep.Run.Unresolved != 2 {
					r.Report("unresolved fixture expected tests=2 unresolved=2, got tests=%d unresolved=%d", rep.Run.Tests, rep.Run.Unresolved)
				}

				// 1. Every dependent closed-observation claim that fired on the resolved
				// control must be withheld when an unresolved helper receives x.
				unresDepRules := FindingRuleMultiset(rep, "test_unresolved_suppresses_dependent_claim")
				for _, depRule := range dependentRules {
					if slices.Contains(unresDepRules, "test_unresolved_suppresses_dependent_claim|"+depRule) {
						r.Report("unresolved declaration emitted dependent closed-check claim %s", depRule)
					}
				}

				// 2. Independently provable local finding (assert True) must survive even
				// when the same declaration contains an unresolved call.
				localRules := FindingRuleMultiset(rep, "test_unresolved_preserves_local_tautology")
				if localRule != "" && !slices.Contains(localRules, "test_unresolved_preserves_local_tautology|"+localRule) {
					r.Report("independently provable local finding %s was suppressed on unresolved declaration (got %v)", localRule, localRules)
				}
			},
		},
		{
			Name:  "witness-replay-validates-admitting-candidates",
			Claim: "Replaying a witness must identify an admitting candidate for each finding.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				scan := binaryScanner(r, invariants.Binary(r.Corpus))
				posDir := initGitFixture(r, map[string]string{
					"prod.py":   sampleProdPy,
					"test_w.py": "from prod import compute_list\n\ndef test_presence_only():\n    x = compute_list(1)\n    assert x is not None\n",
				})
				posRep := scan(posDir)
				if posRep.Run.Tests != 1 || posRep.Run.Unresolved != 0 || posRep.Run.Checks != 1 {
					r.Report("presence-only fixture expected tests=1 unresolved=0 checks=1, got tests=%d unresolved=%d checks=%d",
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
								r.Report("validated witness %s invalid: %v", f.Rule.ID, err)
								continue
							}
							validatedRules = append(validatedRules, f.Rule.ID)
						}
					}
				}
				if len(validatedRules) == 0 {
					r.Report("presence-only test produced no admits finding with a validated counterexample witness")
				}

				// Control: adding an exact equality check (`assert x == [1, 2]`) contradicts
				// the validated candidate during witness replay. Verify the strengthened test
				// is still discovered and resolved with both checks before asserting clearance.
				ctrlDir := initGitFixture(r, map[string]string{
					"prod.py":   sampleProdPy,
					"test_w.py": "from prod import compute_list\n\ndef test_presence_with_exact():\n    x = compute_list(1)\n    assert x is not None\n    assert x == [1, 2]\n",
				})
				ctrlRep := scan(ctrlDir)
				if ctrlRep.Run.Tests != 1 || ctrlRep.Run.Unresolved != 0 || ctrlRep.Run.Checks != 2 {
					r.Report("strengthened control expected tests=1 unresolved=0 checks=2, got tests=%d unresolved=%d checks=%d",
						ctrlRep.Run.Tests, ctrlRep.Run.Unresolved, ctrlRep.Run.Checks)
				}
				ctrlRules := FindingRuleMultiset(ctrlRep, "test_presence_with_exact")
				for _, rid := range validatedRules {
					if slices.Contains(ctrlRules, "test_presence_with_exact|"+rid) {
						r.Report("witness replay failed to reject %s when an exact check contradicts the candidate", rid)
					}
				}
			},
		},
	},
}
