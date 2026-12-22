package main

import (
	"encoding/json"
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// ScanFunc runs a scan over repoDir with extraArgs and returns its decoded engine.Report.
type ScanFunc func(repoDir string, extraArgs ...string) engine.Report

func initGitFixture(t *testing.T, files map[string]string) string {
	dir, err := os.MkdirTemp(t.TempDir(), "fixture-repo-")
	if err := err; err != nil {
		t.Fatal(err)
	}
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
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

func binaryScanner(t *testing.T, bin string) ScanFunc {
	return func(repoDir string, extraArgs ...string) engine.Report {
		args := append([]string{"scan", "--format", "json"}, extraArgs...)
		cmd := exec.Command(bin, args...)
		cmd.Dir = repoDir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("thinmint %v: %v", args, err)
		}
		var rep engine.Report
		if err := json.Unmarshal(out, &rep); err != nil {
			t.Fatal(err)
		}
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
