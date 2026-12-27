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

func loadTargetPolicy(root, head string) (sizebudget.Policy, string, string, error) {
	if head != "" {
		headPolicy, ok, _, err := sizebudget.BasePolicy(root, head, policyPath, decodePolicy)
		if err != nil {
			return sizebudget.Policy{}, "", "", fmt.Errorf("read head policy %s:%s: %w", head, policyPath, err)
		}
		if ok {
			return headPolicy, "head:" + head, "", nil
		}
		// Pre-port historical head without a policy file: apply the checkout
		// policy and record that fallback explicitly in the report.
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(policyPath)))
		if err != nil {
			return sizebudget.Policy{}, "", "", fmt.Errorf("read checkout fallback policy: %w", err)
		}
		policy, err := decodePolicy(raw)
		if err != nil {
			return sizebudget.Policy{}, "", "", err
		}
		note := fmt.Sprintf("head %s predates %s; evaluated with checkout policy", head, policyPath)
		return policy, "checkout-fallback", note, nil
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(policyPath)))
	if err != nil {
		return sizebudget.Policy{}, "", "", fmt.Errorf("read maintainability budgets: %w", err)
	}
	policy, err := decodePolicy(raw)
	if err != nil {
		return sizebudget.Policy{}, "", "", err
	}
	return policy, "working-tree", "", nil
}

func runBudgetCheck(cfg checkConfig) (*checkOutcome, error) {
	if cfg.Root == "" {
		return nil, fmt.Errorf("checkout root is required")
	}
	policy, policySource, headPolicyNote, err := loadTargetPolicy(cfg.Root, cfg.Head)
	if err != nil {
		return nil, err
	}
	var notes []string
	if headPolicyNote != "" {
		notes = append(notes, headPolicyNote)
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
		rep.Notes = notes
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
		out, err := exec.Command("git", "-C", cfg.Root, "rev-parse", "--verify", "HEAD^{commit}").Output()
		if err != nil {
			// No git history (for example, an archive checkout): validate policy and
			// measurement completeness only.
			rep := sizebudget.NewReport(suite, policy, nil, sizebudget.Untouched(policy, headInv.measured, func(_, _ string) bool { return false }), artifactSources(headInv))
			rep.PolicySource = policySource
			rep.Notes = notes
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
	} else if note != "" {
		notes = append(notes, note)
	}

	rep := sizebudget.NewReport(suite, policy, findings, sizebudget.Untouched(policy, headInv.measured, isTouched), artifactSources(headInv))
	rep.PolicySource = policySource
	rep.Base = change.Base
	rep.Head = cfg.Head
	rep.Notes = notes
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
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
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
	// The fixture has its own history and must never write the caller's report.
	env := slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "THINMINT_BUDGET_")
	})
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

	// 7. Historical head uses its own policy; pre-port head records explicit checkout fallback.
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(policyPath))); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, map[string]string{
		"pkg/legacy.go": generateGoFile("pkg", "Legacy", 18),
		"pkg/capped.go": generateGoFile("pkg", "Capped", 15),
	})
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "pre-port-like commit without policy")
	noPolicySHA := gitRun(t, dir, "rev-parse", "HEAD")

	// Restore policy in working tree so checkout fallback exists.
	writeFixture(t, dir, map[string]string{policyPath: smallPolicy})
	histWithPolicy, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Head: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("historical head with policy failed: %v", err)
	}
	if histWithPolicy.Report.PolicySource != "head:"+baseSHA {
		t.Fatalf("PolicySource = %q, want head:%s", histWithPolicy.Report.PolicySource, baseSHA)
	}
	histPrePort, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Head: noPolicySHA, Enforce: true})
	if err != nil {
		t.Fatalf("pre-port historical head failed: %v", err)
	}
	if histPrePort.Report.PolicySource != "checkout-fallback" || len(histPrePort.Report.Notes) == 0 {
		t.Fatalf("expected checkout-fallback and explicit note, got source=%q notes=%v",
			histPrePort.Report.PolicySource, histPrePort.Report.Notes)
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
