// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/invariants/internal/sizebudget"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

const zeroSHA = "0000000000000000000000000000000000000000"

type checkConfig struct {
	Root            string
	Base            string
	Head            string
	Enforce         bool
	Inspect         []string
	ReportPath      string
	IncludeMeasured bool
}

type checkOutcome struct {
	Report         sizebudget.Report
	Failures       []sizebudget.Finding
	FailureMessage string
	InspectOutput  string
	SummaryOutput  string
}

func loadTargetPolicy(root, head string) (sizebudget.Policy, string, error) {
	if head != "" {
		headPolicy, ok, _, err := sizebudget.BasePolicy(root, head, policyPath, decodePolicy)
		if err != nil {
			return sizebudget.Policy{}, "", fmt.Errorf("read head policy %s:%s: %w", head, policyPath, err)
		}
		if !ok {
			return sizebudget.Policy{}, "", fmt.Errorf("missing policy %s at head %s", policyPath, head)
		}
		return headPolicy, "head:" + head, nil
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(policyPath)))
	if err != nil {
		return sizebudget.Policy{}, "", fmt.Errorf("read maintainability budgets: %w", err)
	}
	policy, err := decodePolicy(raw)
	if err != nil {
		return sizebudget.Policy{}, "", err
	}
	return policy, "working-tree", nil
}

func runBudgetCheck(cfg checkConfig) (*checkOutcome, error) {
	if cfg.Root == "" {
		return nil, fmt.Errorf("checkout root is required")
	}
	policy, policySource, err := loadTargetPolicy(cfg.Root, cfg.Head)
	if err != nil {
		return nil, err
	}
	var headInv *inventory
	if cfg.Head != "" {
		headInv, err = measureRevision(cfg.Root, cfg.Head)
	} else {
		headInv, err = measureWorkingTree(cfg.Root)
	}
	if err != nil {
		return nil, fmt.Errorf("measure maintained sources: %w", err)
	}

	base := strings.TrimSpace(cfg.Base)
	if base == zeroSHA {
		base = ""
	}
	if cfg.Enforce && base == "" {
		return nil, fmt.Errorf("THINMINT_BUDGET_BASE is required when THINMINT_BUDGET_ENFORCE=1")
	}

	// Inspect-only mode without a base still reports current size and headroom.
	if base == "" && len(cfg.Inspect) > 0 {
		cs := &sizebudget.ChangeSet{Inspect: cfg.Inspect}
		isTouched := touched(headInv, cs)
		findings := sizebudget.Evaluate(policy, headInv.measured, isTouched)
		rep := sizebudget.NewReport(suite, policy, findings, sizebudget.Untouched(policy, headInv.measured, isTouched), artifactSources(headInv))
		rep.PolicySource = policySource
		rep.Head = cfg.Head
		if cfg.IncludeMeasured {
			rep.Measured = headInv.measured
		}
		if err := sizebudget.WriteReport(cfg.ReportPath, rep); err != nil {
			return nil, err
		}
		return &checkOutcome{
			Report:        rep,
			InspectOutput: sizebudget.InspectSummary(suite, policy, headInv.measured, isTouched, detail(headInv)),
			SummaryOutput: sizebudget.Summary(suite, rep, detail(headInv)),
		}, nil
	}

	// Outside enforce mode, default base to HEAD if available so ordinary local
	// `go test ./...` stays usable while still checking uncommitted edits.
	if base == "" {
		out, err := testgit.Command(cfg.Root, "rev-parse", "--verify", "HEAD^{commit}").Output()
		if err != nil {
			// No git history (for example, an archive checkout): validate policy and
			// measurement completeness only.
			rep := sizebudget.NewReport(suite, policy, nil, sizebudget.Untouched(policy, headInv.measured, func(_, _ string) bool { return false }), artifactSources(headInv))
			rep.PolicySource = policySource
			if cfg.IncludeMeasured {
				rep.Measured = headInv.measured
			}
			if err := sizebudget.WriteReport(cfg.ReportPath, rep); err != nil {
				return nil, err
			}
			return &checkOutcome{
				Report:        rep,
				SummaryOutput: sizebudget.Summary(suite, rep, detail(headInv)),
			}, nil
		}
		base = strings.TrimSpace(string(out))
	}

	change, err := sizebudget.ComputeChangeSet(cfg.Root, base, cfg.Head, cfg.Inspect)
	if err != nil {
		return nil, fmt.Errorf("compute change set: %w", err)
	}
	baseInv, err := measureRevision(cfg.Root, change.Base)
	if err != nil {
		return nil, fmt.Errorf("measure budget base %s: %w", change.Base, err)
	}

	isTouched := touched(headInv, change)
	findings := sizebudget.EvaluateGrowth(policy, baseInv.measured, headInv.measured, isTouched)

	basePolicy, ok, note, err := sizebudget.BasePolicy(cfg.Root, change.Base, policyPath, decodePolicy)
	if err != nil {
		return nil, fmt.Errorf("read base maintainability budgets: %w", err)
	}
	if ok {
		findings = append(findings, sizebudget.PolicyChanges(basePolicy, policy)...)
	}

	rep := sizebudget.NewReport(suite, policy, findings, sizebudget.Untouched(policy, headInv.measured, isTouched), artifactSources(headInv))
	rep.PolicySource = policySource
	rep.Base = change.Base
	rep.Head = cfg.Head
	if note != "" {
		rep.Notes = []string{note}
	}
	if cfg.IncludeMeasured {
		rep.Measured = headInv.measured
	}
	if err := sizebudget.WriteReport(cfg.ReportPath, rep); err != nil {
		return nil, err
	}

	outcome := &checkOutcome{
		Report:        rep,
		SummaryOutput: sizebudget.Summary(suite, rep, detail(headInv)),
	}
	if len(cfg.Inspect) > 0 {
		outcome.InspectOutput = sizebudget.InspectSummary(suite, policy, headInv.measured, isTouched, detail(headInv))
	}
	if failures := sizebudget.Failures(findings); len(failures) > 0 {
		outcome.Failures = failures
		outcome.FailureMessage = sizebudget.FailureReport(suite, failures, detail(headInv))
	}
	return outcome, nil
}

func parseInspectEnv(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// TestStructuralBudgets enforces structural size budgets on touched Go files,
// directories, and production types, and serves as the inspect-before-edit
// entry point when THINMINT_BUDGET_INSPECT is set.
func TestStructuralBudgets(t *testing.T) {
	root := os.Getenv("THINMINT_BUDGET_ROOT")
	if root == "" {
		var err error
		root, err = findCheckoutRoot()
		if err != nil {
			t.Fatalf("find checkout root: %v", err)
		}
	}
	cfg := checkConfig{
		Root:            root,
		Base:            os.Getenv("THINMINT_BUDGET_BASE"),
		Head:            os.Getenv("THINMINT_BUDGET_HEAD"),
		Enforce:         os.Getenv("THINMINT_BUDGET_ENFORCE") == "1",
		Inspect:         parseInspectEnv(os.Getenv("THINMINT_BUDGET_INSPECT")),
		ReportPath:      os.Getenv("THINMINT_BUDGET_REPORT"),
		IncludeMeasured: os.Getenv("THINMINT_BUDGET_INCLUDE_MEASURED") == "1",
	}

	outcome, err := runBudgetCheck(cfg)
	if err != nil {
		t.Fatalf("structural budgets: %v", err)
	}
	if outcome.SummaryOutput != "" {
		t.Log("\n" + outcome.SummaryOutput)
	}
	if outcome.InspectOutput != "" {
		t.Log("\n" + outcome.InspectOutput)
	}
	if len(outcome.Failures) > 0 && (cfg.Enforce || len(cfg.Inspect) == 0) {
		t.Fatal(outcome.FailureMessage)
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testgit.Run(t, dir, args...)
}

func generateGoFile(pkg, funcPrefix string, bodyLines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nfunc %s() int {\n\tx := 0\n", pkg, funcPrefix)
	for i := 0; i < bodyLines; i++ {
		fmt.Fprintf(&b, "\tx += %d\n", i+1)
	}
	b.WriteString("\treturn x\n}\n")
	return b.String()
}

// TestStructuralBudgetsCIInvocationRejectsSeededGrowth verifies the actual
// fail-closed CI invocation against seeded growth, shrinkage, missing base,
// test-file warning treatment, moves, deletions, and explicit caps.
func TestStructuralBudgetsCIInvocationRejectsSeededGrowth(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")

	smallPolicy := `limits:
  source_files: {warn: 8, limit: 15}
  test_files: {warn: 8}
  source_directories: {warn: 2, limit: 4}
  test_directories: {warn: 2, limit: 4}
  go_struct_fields: {warn: 2, limit: 4}
  go_receiver_methods: {warn: 2, limit: 4}
  go_receiver_lines: {warn: 8, limit: 15}
exceptions:
  source_files:
    pkg/capped.go:
      cap: 20
      owner: core
      reason: fixed table
`
	writeFixture(t, dir, map[string]string{
		policyPath:       smallPolicy,
		"pkg/legacy.go":  generateGoFile("pkg", "Legacy", 18), // 22 code lines > limit 15
		"pkg/capped.go":  generateGoFile("pkg", "Capped", 15), // 19 code lines <= cap 20
		"pkg/ok.go":      generateGoFile("pkg", "OK", 3),      // 7 code lines
		"pkg/ok_test.go": generateGoFile("pkg", "TestOK", 25),
	})
	gitRun(t, dir, "add", "pkg")
	gitRun(t, dir, "commit", "-q", "-m", "sources before budgets")
	beforePolicy := gitRun(t, dir, "rev-parse", "HEAD")
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	baseSHA := gitRun(t, dir, "rev-parse", "HEAD")

	// 1. Missing base fails closed under enforce mode.
	if _, err := runBudgetCheck(checkConfig{Root: dir, Enforce: true}); err == nil {
		t.Fatal("expected enforce mode without base to fail closed")
	}

	// 2. Seeded shrinkage of legacy debt + large test file edit passes (legacy_debt + over_warn).
	writeFixture(t, dir, map[string]string{
		"pkg/legacy.go":  generateGoFile("pkg", "Legacy", 16), // shrank from 22 to 20
		"pkg/ok_test.go": generateGoFile("pkg", "TestOK", 30), // test_files has no hard limit
	})
	shrinkOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("shrinkage check failed unexpectedly: %v", err)
	}
	if len(shrinkOut.Failures) != 0 {
		t.Fatalf("expected shrinkage + test_files warning to pass, got failures:\n%s", shrinkOut.FailureMessage)
	}
	if shrinkOut.Report.LegacyCount != 1 || shrinkOut.Report.WarningCnt != 1 {
		t.Fatalf("expected 1 legacy_debt and 1 over_warn, got legacy=%d warn=%d findings=%+v",
			shrinkOut.Report.LegacyCount, shrinkOut.Report.WarningCnt, shrinkOut.Report.Findings)
	}

	// 3. Seeded growth of legacy debt fails via the actual CI `go test` invocation.
	writeFixture(t, dir, map[string]string{
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 20), // grew from 22 to 24
	})
	checkoutRoot, err := findCheckoutRoot()
	if err != nil {
		t.Fatalf("find checkout root: %v", err)
	}
	cmd := exec.Command("go", "test", "-count=1", "./test/invariants/maintainability", "-run", "^TestStructuralBudgets$")
	cmd.Dir = checkoutRoot
	// The fixture has its own history and must never write the caller's report
	// or inherit repository-routing GIT_* overrides.
	env := testgit.StripEnv(slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "THINMINT_BUDGET_")
	}))
	cmd.Env = append(env,
		"THINMINT_BUDGET_ROOT="+dir,
		"THINMINT_BUDGET_BASE="+baseSHA,
		"THINMINT_BUDGET_ENFORCE=1",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected CI invocation to reject seeded growth, but it passed:\n%s", out)
	}
	if !strings.Contains(string(out), `over_limit: source_files["pkg/legacy.go"]`) {
		t.Fatalf("expected over_limit report for pkg/legacy.go, got:\n%s", out)
	}

	// 4. Exceeding an explicit exception cap fails as over_cap.
	writeFixture(t, dir, map[string]string{
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 18), // restore
		"pkg/capped.go": generateGoFile("pkg", "Capped", 18), // 22 > cap 20
	})
	capOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("cap check error: %v", err)
	}
	if len(capOut.Failures) != 1 || capOut.Failures[0].Kind != sizebudget.OverCap {
		t.Fatalf("expected 1 over_cap failure, got %+v", capOut.Failures)
	}

	// 5. Silent policy weakening alongside growth is rejected.
	weakenedPolicy := `limits:
  source_files: {warn: 8, limit: 30}
  test_files: {warn: 8}
  source_directories: {warn: 2, limit: 4}
  test_directories: {warn: 2, limit: 4}
  go_struct_fields: {warn: 2, limit: 4}
  go_receiver_methods: {warn: 2, limit: 4}
  go_receiver_lines: {warn: 8, limit: 15}
exceptions: {}
`
	writeFixture(t, dir, map[string]string{
		policyPath:      weakenedPolicy,
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 20), // grew from 22 to 24
		"pkg/capped.go": generateGoFile("pkg", "Capped", 15), // restore
	})
	weakOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("weakened policy check error: %v", err)
	}
	var sawWeakened bool
	for _, f := range weakOut.Failures {
		if f.Kind == sizebudget.LimitWeakened && f.Category == "source_files" && f.ID == "limit" {
			sawWeakened = true
		}
	}
	if !sawWeakened {
		t.Fatalf("expected limit_weakened failure for raised source_files limit, got %+v", weakOut.Failures)
	}

	// 6. Stale exceptions (vanished artifact or shrunk below limit) are rejected.
	stalePolicy := smallPolicy + "    pkg/vanished.go:\n      cap: 20\n      owner: core\n      reason: old file\n"
	writeFixture(t, dir, map[string]string{
		policyPath:      stalePolicy,
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 18), // restore
		"pkg/capped.go": generateGoFile("pkg", "Capped", 5),  // shrunk below limit 15
	})
	staleOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("stale exception check error: %v", err)
	}
	staleKinds := map[sizebudget.Kind]bool{}
	for _, f := range staleOut.Failures {
		staleKinds[f.Kind] = true
	}
	if !staleKinds[sizebudget.Unneeded] || !staleKinds[sizebudget.Vanished] {
		t.Fatalf("expected both unneeded_exception and vanished_exception failures, got %+v", staleOut.Failures)
	}

	// 7. A base can predate the policy. A target must have its own.
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(policyPath))); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", "--", policyPath)
	gitRun(t, dir, "commit", "-q", "-m", "remove policy")
	deleted := gitRun(t, dir, "rev-parse", "HEAD")

	introduced, err := runBudgetCheck(checkConfig{Root: dir, Base: beforePolicy, Head: baseSHA, Enforce: true})
	if err != nil {
		t.Fatal(err)
	}
	if introduced.Report.PolicySource != "head:"+baseSHA || len(introduced.Report.Notes) == 0 || len(introduced.Failures) != 0 {
		t.Fatalf("unexpected policy introduction: %+v", introduced)
	}
	writeFixture(t, dir, map[string]string{policyPath: smallPolicy})
	if _, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Head: deleted, Enforce: true}); err == nil {
		t.Fatal("explicit target without policy borrowed the checkout policy")
	}

	// 8. Production files named *_testsupport.go or *_testutil.go are compiled into
	// production binaries and must be measured under source_files, not test_files.
	writeFixture(t, dir, map[string]string{
		policyPath:               smallPolicy,
		"pkg/legacy.go":          generateGoFile("pkg", "Legacy", 18),
		"pkg/capped.go":          generateGoFile("pkg", "Capped", 15),
		"pkg/big_testsupport.go": generateGoFile("pkg", "BigSupport", 20), // 24 lines > limit 15
	})
	tsOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("testsupport check error: %v", err)
	}
	foundSupportFail := false
	for _, f := range tsOut.Failures {
		if f.Category == "source_files" && f.ID == "pkg/big_testsupport.go" && f.Kind == sizebudget.OverLimit {
			foundSupportFail = true
		}
	}
	if !foundSupportFail {
		t.Fatalf("expected over_limit on source_files[pkg/big_testsupport.go], got failures=%+v", tsOut.Failures)
	}
	if err := os.Remove(filepath.Join(dir, "pkg", "big_testsupport.go")); err != nil {
		t.Fatal(err)
	}

	// 9. Self-granting a new exception or raising an existing cap fails the budget check.
	selfGrantedPolicy := smallPolicy + `    pkg/ok.go:
      cap: 50
      owner: self
      reason: self-granted
`
	writeFixture(t, dir, map[string]string{
		policyPath:      selfGrantedPolicy,
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 18),
		"pkg/capped.go": generateGoFile("pkg", "Capped", 15),
	})
	excOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("self-granted exception check error: %v", err)
	}
	foundExcFail := false
	for _, f := range excOut.Failures {
		if f.Kind == sizebudget.ExceptionChanged && f.ID == "pkg/ok.go" {
			foundExcFail = true
		}
	}
	if !foundExcFail {
		t.Fatalf("expected ExceptionChanged failure for self-granted pkg/ok.go exception, got failures=%+v", excOut.Failures)
	}
}

// TestStructuralBudgetsChangeSetAccuracyAtGrowthGate verifies at the real
// growth gate that:
//   - untracked, staged, and committed additions trigger identical declaration
//     and file failures even when declarations begin after line 1;
//   - tracked edits outside an existing oversized declaration leave it untouched;
//   - adversarial diff prefix and path quoting configs (diff.noprefix,
//     diff.mnemonicPrefix, core.quotepath) neither drop nor misattribute growth
//     on b/-prefixed or non-ASCII paths while unchanged controls stay clear.
func TestStructuralBudgetsChangeSetAccuracyAtGrowthGate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	gitRun(t, dir, "config", "diff.noprefix", "true")
	gitRun(t, dir, "config", "diff.mnemonicPrefix", "true")
	gitRun(t, dir, "config", "core.quotepath", "true")

	smallPolicy := `limits:
  source_files: {warn: 8, limit: 15}
  test_files: {warn: 8}
  source_directories: {warn: 2, limit: 6}
  test_directories: {warn: 2, limit: 6}
  go_struct_fields: {warn: 2, limit: 4}
  go_receiver_methods: {warn: 2, limit: 4}
  go_receiver_lines: {warn: 8, limit: 15}
exceptions: {}
`
	trackedWithLegacyStruct := strings.Join([]string{
		"package pkg",
		"",
		"func Helper() int { return 1 }",
		"",
		"type LegacyStruct struct {",
		"\tF1 int",
		"\tF2 int",
		"\tF3 int",
		"\tF4 int",
		"\tF5 int",
		"}",
		"",
	}, "\n")

	writeFixture(t, dir, map[string]string{
		policyPath:        smallPolicy,
		"pkg/tracked.go":  trackedWithLegacyStruct,
		"pkg/legacy.go":   generateGoFile("pkg", "Legacy", 18),   // 22 lines > limit 15 (unchanged control)
		"b/pkg/legacy.go": generateGoFile("bpkg", "BLegacy", 18), // 22 lines > limit 15
		"pkg/café.go":     generateGoFile("pkg", "Cafe", 18),     // 22 lines > limit 15
	})
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	baseSHA := gitRun(t, dir, "rev-parse", "HEAD")

	// Control 1: clean unchanged checkout passes with zero failures.
	cleanOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("clean control error: %v", err)
	}
	if len(cleanOut.Failures) != 0 {
		t.Fatalf("clean control failed unexpectedly: %+v", cleanOut.Failures)
	}

	// Control 2: editing Helper outside LegacyStruct leaves LegacyStruct untouched.
	writeFixture(t, dir, map[string]string{
		"pkg/tracked.go": strings.Replace(trackedWithLegacyStruct, "return 1", "return 2", 1),
	})
	helperOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("helper edit check error: %v", err)
	}
	if len(helperOut.Failures) != 0 {
		t.Fatalf("tracked edit outside LegacyStruct unexpectedly failed: %+v", helperOut.Failures)
	}
	writeFixture(t, dir, map[string]string{"pkg/tracked.go": trackedWithLegacyStruct})

	// T004: growth in b/pkg/legacy.go and pkg/café.go under diff.noprefix +
	// diff.mnemonicPrefix + core.quotepath must fail on those exact files while
	// unchanged pkg/legacy.go stays clear.
	writeFixture(t, dir, map[string]string{
		"b/pkg/legacy.go": generateGoFile("bpkg", "BLegacy", 20), // grew 22 -> 24
		"pkg/café.go":     generateGoFile("pkg", "Cafe", 20),     // grew 22 -> 24
	})
	prefixOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("prefix/quoted growth check error: %v", err)
	}
	failedFiles := map[string]bool{}
	for _, f := range prefixOut.Failures {
		if f.Category == "source_files" && f.Kind == sizebudget.OverLimit {
			failedFiles[f.ID] = true
		}
	}
	if !failedFiles["b/pkg/legacy.go"] || !failedFiles["pkg/café.go"] {
		t.Fatalf("expected over_limit for b/pkg/legacy.go and pkg/café.go, got failures=%+v", prefixOut.Failures)
	}
	if failedFiles["pkg/legacy.go"] {
		t.Fatalf("unchanged control pkg/legacy.go was misattributed as failing: %+v", prefixOut.Failures)
	}
	// Restore before T010 staging comparison.
	writeFixture(t, dir, map[string]string{
		"b/pkg/legacy.go": generateGoFile("bpkg", "BLegacy", 18),
		"pkg/café.go":     generateGoFile("pkg", "Cafe", 18),
	})

	// T010: adding an oversized struct declared after line 1 must produce the
	// same go_struct_fields over_limit failure whether untracked, staged, or committed.
	oversizedAdded := strings.Join([]string{
		"package pkg",
		"",
		"// header line 1",
		"// header line 2",
		"type Wide struct {",
		"\tA int",
		"\tB int",
		"\tC int",
		"\tD int",
		"\tE int",
		"}",
		"",
	}, "\n")
	writeFixture(t, dir, map[string]string{"pkg/wide.go": oversizedAdded})

	expectWideFailure := func(stage string, head string) {
		t.Helper()
		out, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Head: head, Enforce: true})
		if err != nil {
			t.Fatalf("%s check error: %v", stage, err)
		}
		var got []string
		for _, f := range out.Failures {
			got = append(got, fmt.Sprintf("%s:%s:%s", f.Kind, f.Category, f.ID))
		}
		slices.Sort(got)
		want := []string{"over_limit:go_struct_fields:pkg/pkg.Wide"}
		if !slices.Equal(got, want) {
			t.Fatalf("%s failures = %v, want %v", stage, got, want)
		}
	}

	expectWideFailure("untracked", "")
	gitRun(t, dir, "add", "pkg/wide.go")
	expectWideFailure("staged", "")
	gitRun(t, dir, "commit", "-q", "-m", "add wide")
	headSHA := gitRun(t, dir, "rev-parse", "HEAD")
	expectWideFailure("committed", headSHA)
}

func TestStructuralBudgetsIsolatedFromInheritedGitEnv(t *testing.T) {
	smallPolicy := `limits:
  source_files: {warn: 8, limit: 15}
  test_files: {warn: 8}
  source_directories: {warn: 2, limit: 4}
  test_directories: {warn: 2, limit: 4}
  go_struct_fields: {warn: 2, limit: 4}
  go_receiver_methods: {warn: 2, limit: 4}
  go_receiver_lines: {warn: 8, limit: 15}
exceptions: {}
`
	runFixture := func(t *testing.T, dir string) []sizebudget.Finding {
		t.Helper()
		gitRun(t, dir, "init", "-q")
		writeFixture(t, dir, map[string]string{
			policyPath:      smallPolicy,
			"pkg/legacy.go": generateGoFile("pkg", "Legacy", 18), // 22 > 15
		})
		gitRun(t, dir, "add", ".")
		gitRun(t, dir, "commit", "-q", "-m", "base")
		baseSHA := gitRun(t, dir, "rev-parse", "HEAD")

		writeFixture(t, dir, map[string]string{
			"pkg/legacy.go": generateGoFile("pkg", "Legacy", 20), // grew 22 -> 24
		})
		out, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
		if err != nil {
			t.Fatalf("runBudgetCheck: %v", err)
		}
		return out.Failures
	}

	// Clean no-override control.
	controlFailures := runFixture(t, t.TempDir())
	if len(controlFailures) != 1 || controlFailures[0].Kind != sizebudget.OverLimit {
		t.Fatalf("clean control failures = %+v, want 1 over_limit", controlFailures)
	}

	for _, tc := range []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "index-only override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
		{
			name: "full override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			gitRun(t, foreign, "init", "-q")
			writeFixture(t, foreign, map[string]string{"foreign.go": "package foreign\n"})
			gitRun(t, foreign, "add", ".")
			gitRun(t, foreign, "commit", "-q", "-m", "foreign")
			beforeCommits := gitRun(t, foreign, "rev-list", "--all")
			beforeRefs := gitRun(t, foreign, "show-ref")
			beforeIndex := gitRun(t, foreign, "ls-files", "--stage")

			tc.apply(t, foreign)

			got := runFixture(t, t.TempDir())
			if len(got) != len(controlFailures) || got[0].Kind != controlFailures[0].Kind || got[0].ID != controlFailures[0].ID {
				t.Fatalf("failures under %s = %+v, want clean control %+v", tc.name, got, controlFailures)
			}
			if after := gitRun(t, foreign, "rev-list", "--all"); after != beforeCommits {
				t.Errorf("foreign commits changed: got %q, want %q", after, beforeCommits)
			}
			if after := gitRun(t, foreign, "show-ref"); after != beforeRefs {
				t.Errorf("foreign refs changed: got %q, want %q", after, beforeRefs)
			}
			if after := gitRun(t, foreign, "ls-files", "--stage"); after != beforeIndex {
				t.Errorf("foreign index changed: got %q, want %q", after, beforeIndex)
			}
		})
	}
}
