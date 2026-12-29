package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// arrayLimitBetween finds a per-file syntax array limit that accepts small and
// rejects large with syntax.ErrArrayLimit without allocating 128 MiB.
func arrayLimitBetween(t *testing.T, path, small, large string) uintptr {
	t.Helper()
	s, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no language for %s", path)
	}
	fits := func(src string, limit int) bool {
		st := syntax.NewStorage(syntax.StorageLimit, uintptr(limit))
		_, err := st.Parse(path, s, []byte(src))
		if err != nil && !errors.Is(err, syntax.ErrArrayLimit) {
			t.Fatalf("unexpected parse error at limit %d: %v", limit, err)
		}
		return err == nil
	}
	need := sort.Search(1<<20, func(n int) bool { return n > 0 && fits(small, n) })
	if need >= 1<<20 {
		t.Fatalf("small source did not fit below 1 MiB of syntax arrays")
	}
	limit := uintptr(need)
	if fits(large, int(limit)) {
		t.Fatalf("large source unexpectedly fit within %d bytes", limit)
	}
	return limit
}

func paddedPython(header string, stmts int) string {
	var b strings.Builder
	b.WriteString(header)
	for i := range stmts {
		fmt.Fprintf(&b, "VALUE_%d = %d\n", i, i)
	}
	return b.String()
}

func TestPerFileArrayLimitDependencyAndUnknownImport(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const testSrc = "from dep import helper\n\ndef test_app():\n    assert helper() == 1\n"
	depSrc := paddedPython("def helper():\n    return 1\n", 120)
	if err := os.WriteFile("test_app.py", []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("dep.py", []byte(depSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_app.py", "dep.py")
	testgit.Run(t, dir, "commit", "-qm", "base")

	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1}
	full, err := scan(plan, opts, syntax.NewStorage(syntax.StorageLimit, syntax.ArrayLimit), graph.FileLimit)
	if err != nil {
		t.Fatalf("full scan failed: %v", err)
	}
	if full.Run.Tests != 1 || full.Run.Checks != 1 || full.Run.Unresolved != 0 {
		t.Fatalf("expected full scan to resolve dep.helper (tests=1 checks=1 unresolved=0), got tests=%d checks=%d unresolved=%d", full.Run.Tests, full.Run.Checks, full.Run.Unresolved)
	}

	limit := arrayLimitBetween(t, "dep.py", testSrc, depSrc)
	rep, err := scan(plan, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("scan aborted on dependency array limit: %v", err)
	}
	if rep.Run.Tests != 1 {
		t.Fatalf("tests=%d, want 1", rep.Run.Tests)
	}
	if len(rep.Run.Errors) != 0 {
		t.Fatalf("unexpected scanner errors: %+v", rep.Run.Errors)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.Contains(w, "dep.py") && strings.Contains(w, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected dep.py array-limit warning, got %+v", rep.Run.Warnings)
	}
	if rep.Run.Unresolved == 0 {
		t.Fatalf("refused dependency import was resolved instead of staying unknown: unresolved=%d", rep.Run.Unresolved)
	}
	facts, err := inspectFactsWithStorage(opts, "test_app.py::test_app", "", "", syntax.NewStorage(syntax.StorageLimit, limit))
	if err != nil {
		t.Fatalf("inspectFactsWithStorage failed: %v", err)
	}
	if !slices.ContainsFunc(facts.Unknowns, func(u UnknownEntry) bool {
		return u.Reason == "unresolved call" && u.Call == "helper"
	}) {
		t.Fatalf("expected unresolved call for imported helper in unknowns, got %+v", facts.Unknowns)
	}
}

func TestPerFileArrayLimitTestFile(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const smallSrc = "def test_small():\n    assert True\n"
	bigSrc := paddedPython("def test_big():\n    assert True\n", 120)
	if err := os.WriteFile("test_small.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_big.py", []byte(bigSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_small.py", "test_big.py")
	testgit.Run(t, dir, "commit", "-qm", "base")

	limit := arrayLimitBetween(t, "test_big.py", smallSrc, bigSrc)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1}
	rep, err := scan(&query.Plan{}, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("scan aborted on test file array limit: %v", err)
	}
	if rep.Run.Tests != 1 {
		t.Fatalf("tests=%d, want 1", rep.Run.Tests)
	}
	if len(rep.Run.Errors) != 0 {
		t.Fatalf("unexpected scanner errors: %+v", rep.Run.Errors)
	}
	if !slices.ContainsFunc(rep.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
		return u.Path == "test_big.py" && strings.Contains(u.Reason, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected test_big.py in UnanalyzedPaths with array limit reason, got %+v", rep.Run.UnanalyzedPaths)
	}
	if !rep.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to be marked incomplete for unanalyzed test file")
	}
}

func TestPerFileArrayLimitBaseOnlyTestFile(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const smallSrc = "def test_case():\n    assert compute() == 2\n"
	bigSrc := paddedPython("def test_case():\n    assert compute() == 2\n", 120)
	const baseWeakened = "def test_weak():\n    assert compute() == 2\n"
	const headWeakened = "def test_weak():\n    assert compute() >= 2\n"
	if err := os.WriteFile("test_case.py", []byte(bigSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_weak.py", []byte(baseWeakened), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_case.py", "test_weak.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("test_case.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_weak.py", []byte(headWeakened), 0o600); err != nil {
		t.Fatal(err)
	}

	limit := arrayLimitBetween(t, "test_case.py", smallSrc, bigSrc)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD"}
	rep, err := scan(plan, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("changed scan aborted on base-only array limit: %v", err)
	}
	if rep.Run.Tests != 2 {
		t.Fatalf("tests=%d, want 2 (test_case.py and test_weak.py)", rep.Run.Tests)
	}
	if len(rep.Run.Errors) != 0 {
		t.Fatalf("unexpected scanner errors: %+v", rep.Run.Errors)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "base ") && strings.Contains(w, "test_case.py") && strings.Contains(w, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected base array-limit warning for test_case.py, got %+v", rep.Run.Warnings)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.Contains(w, "test_case.py") && strings.Contains(w, "no unique comparable base")
	}) {
		t.Fatalf("expected ambiguous base warning for test_case.py, got %+v", rep.Run.Warnings)
	}
	if !slices.ContainsFunc(rep.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
		return u.Path == "test_case.py" && strings.HasPrefix(u.Reason, inBase) && strings.Contains(u.Reason, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected test_case.py in UnanalyzedPaths with base array-limit reason, got %+v", rep.Run.UnanalyzedPaths)
	}
	if !rep.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to be marked incomplete for base-only refused test file")
	}
	sawReadableChange := false
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.Scope != "change" {
				continue
			}
			if g.Declaration.Path == "test_case.py" {
				t.Fatalf("unexpected change finding from base-only refused test file: %+v", f)
			}
			if g.Declaration.Path == "test_weak.py" {
				sawReadableChange = true
			}
		}
	}
	if !sawReadableChange {
		t.Fatalf("expected readable pair test_weak.py to produce a change finding, got groups=%+v", rep.Groups)
	}
}

func TestPerFileArrayLimitBaseOnlyNonTestFile(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const smallDep = "VALUE = 1\n"
	bigDep := paddedPython("VALUE = 1\n", 120)
	const testSrc = "def test_small():\n    assert True\n"
	if err := os.WriteFile("dep.py", []byte(bigDep), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_small.py", []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "dep.py", "test_small.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("dep.py", []byte(smallDep), 0o600); err != nil {
		t.Fatal(err)
	}

	limit := arrayLimitBetween(t, "dep.py", testSrc, bigDep)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD"}
	rep, err := scan(&query.Plan{}, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("changed scan aborted on base-only non-test array limit: %v", err)
	}
	if len(rep.Run.Errors) != 0 {
		t.Fatalf("unexpected scanner errors: %+v", rep.Run.Errors)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "base ") && strings.Contains(w, "dep.py") && strings.Contains(w, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected base array-limit warning for dep.py, got %+v", rep.Run.Warnings)
	}
	if len(rep.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("expected non-test base refusal to stay out of UnanalyzedPaths, got %+v", rep.Run.UnanalyzedPaths)
	}
	if rep.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to stay complete for base-only non-test refusal")
	}
}

func TestPerFileArrayLimitBaseOnlyUnselectedTestFile(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const smallSrc = "def test_small():\n    assert True\n"
	bigSrc := paddedPython("def test_other():\n    assert True\n", 120)
	if err := os.WriteFile("test_small.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_other.py", []byte(bigSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_small.py", "test_other.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("test_other.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_small.py", []byte(smallSrc+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	limit := arrayLimitBetween(t, "test_other.py", smallSrc, bigSrc)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD", Paths: []string{"test_small.py"}}
	rep, err := scan(&query.Plan{}, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("changed scan aborted on unselected base-only array limit: %v", err)
	}
	if len(rep.Run.Errors) != 0 {
		t.Fatalf("unexpected scanner errors: %+v", rep.Run.Errors)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "base ") && strings.Contains(w, "test_other.py") && strings.Contains(w, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected base array-limit warning for test_other.py, got %+v", rep.Run.Warnings)
	}
	if len(rep.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("expected unselected test base refusal to stay out of UnanalyzedPaths, got %+v", rep.Run.UnanalyzedPaths)
	}
	if rep.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to stay complete for unselected base-only test refusal")
	}
}

func TestPerFileArrayLimitUnchangedTestWithChangedHelper(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const baseHelper = "def helper():\n    return 1\n"
	const headHelper = "def helper():\n    return 2\n"
	const smallTest = "from helper import helper\n\ndef test_small():\n    assert helper() == 2\n"
	bigTest := paddedPython("from helper import helper\n\ndef test_big():\n    assert helper() == 1\n", 120)
	if err := os.WriteFile("helper.py", []byte(baseHelper), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_small.py", []byte(smallTest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_big.py", []byte(bigTest), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "helper.py", "test_small.py", "test_big.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("helper.py", []byte(headHelper), 0o600); err != nil {
		t.Fatal(err)
	}

	limit := arrayLimitBetween(t, "test_big.py", smallTest, bigTest)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD"}
	rep, err := scan(plan, opts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("changed scan aborted: %v", err)
	}
	if rep.Run.Tests != 1 {
		t.Fatalf("tests=%d, want 1 (readable neighbour test_small.py)", rep.Run.Tests)
	}
	if !slices.ContainsFunc(rep.Run.Warnings, func(w string) bool {
		return strings.Contains(w, "test_big.py") && strings.Contains(w, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected array-limit warning for unchanged test_big.py, got %+v", rep.Run.Warnings)
	}
	if len(rep.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("expected unchanged unread test_big.py to stay out of UnanalyzedPaths, got %+v", rep.Run.UnanalyzedPaths)
	}
	if rep.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to stay complete when unread file was not changed")
	}

	// Control: naming the unchanged unread file explicitly reports it as a gap.
	explicitOpts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD", Paths: []string{"test_big.py"}}
	explicit, err := scan(plan, explicitOpts, syntax.NewStorage(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("explicit changed scan aborted: %v", err)
	}
	if !slices.ContainsFunc(explicit.Run.UnanalyzedPaths, func(u Unanalyzed) bool {
		return u.Path == "test_big.py" && strings.Contains(u.Reason, syntax.ErrArrayLimit.Error())
	}) {
		t.Fatalf("expected explicitly named test_big.py in UnanalyzedPaths, got %+v", explicit.Run.UnanalyzedPaths)
	}
	if !explicit.Run.Incomplete(true) {
		t.Fatalf("expected gate scan to be marked incomplete when unread file is explicitly named")
	}
}

func TestPerFileArrayLimitInspectDiffAndExplain(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const smallSrc = "def test_small():\n    assert True\n"
	bigSrc := paddedPython("def test_big():\n    assert True\n", 120)
	if err := os.WriteFile("test_small.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_big.py", []byte(bigSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_small.py", "test_big.py")
	testgit.Run(t, dir, "commit", "-qm", "base")

	limit := arrayLimitBetween(t, "test_big.py", smallSrc, bigSrc)
	opts := Options{Frameworks: frameworks.Builtin(), Workers: 1}
	newLimited := func() *syntax.Storage { return syntax.NewStorage(syntax.StorageLimit, limit) }

	// Inspect, comparison, and explain must report why the file was not read (not "test ... not found").
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"inspect", func() error {
			_, err := inspectFactsWithStorage(opts, "test_big.py::test_big", "", "", newLimited())
			return err
		}},
		{"diff_left", func() error {
			_, err := inspectFactsDiffWithStorage(opts, "test_big.py::test_big", "test_small.py::test_small", "", "", newLimited())
			return err
		}},
		{"diff_right", func() error {
			_, err := inspectFactsDiffWithStorage(opts, "test_small.py::test_small", "test_big.py::test_big", "", "", newLimited())
			return err
		}},
		{"explain", func() error {
			_, err := explainRuleWithStorage(plan, opts, "T405", "test_big.py::test_big", newLimited())
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil {
				t.Fatalf("%s unexpectedly succeeded on file over array limit", tc.name)
			}
			if !strings.Contains(err.Error(), "test_big.py") || strings.Contains(err.Error(), "test_small.py") {
				t.Fatalf("%s error = %q, want it to name test_big.py (and not test_small.py)", tc.name, err.Error())
			}
			if !strings.Contains(err.Error(), syntax.ErrArrayLimit.Error()) {
				t.Fatalf("%s error = %q, want array-limit reason", tc.name, err.Error())
			}
			if strings.Contains(err.Error(), "not found") {
				t.Fatalf("%s error = %q, must not say test was not found", tc.name, err.Error())
			}
		})
	}

	// Control: a missing test in a readable file keeps its present message.
	const wantMissing = `test "test_missing" not found in test_small.py`
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"inspect_missing", func() error {
			_, err := inspectFactsWithStorage(opts, "test_small.py::test_missing", "", "", newLimited())
			return err
		}},
		{"diff_missing", func() error {
			_, err := inspectFactsDiffWithStorage(opts, "test_small.py::test_small", "test_small.py::test_missing", "", "", newLimited())
			return err
		}},
		{"explain_missing", func() error {
			_, err := explainRuleWithStorage(plan, opts, "T405", "test_small.py::test_missing", newLimited())
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil || err.Error() != wantMissing {
				t.Fatalf("%s error = %v, want %q", tc.name, err, wantMissing)
			}
		})
	}
}

func TestMayHoldTestsDoesNotReparseReadRefusal(t *testing.T) {
	dir := t.TempDir()
	const path = "dep.py"
	if err := os.WriteFile(filepath.Join(dir, path), []byte("VALUE = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reason := syntax.ErrArrayLimit.Error()
	s := &snapshot{
		root:     checkout{root: dir},
		files:    map[string]string{path: "already-read"},
		bad:      map[string]bool{path: true},
		unread:   map[string]string{path: reason},
		selected: map[string]bool{path: true},
		code:     map[string]index.Code{path: {Known: false, Why: reason}},
		named:    &selection{storage: syntax.NewStorage(syntax.StorageLimit, syntax.ArrayLimit), set: frameworks.Builtin()},
	}
	got, err := s.mayHoldTests(nil, nil, nil)
	if err != nil {
		t.Fatalf("mayHoldTests failed: %v", err)
	}
	if len(got) != 1 || got[0].Path != path || !strings.Contains(got[0].Reason, reason) {
		t.Fatalf("expected refused working file to reuse its recorded reason without reparsing, got %+v", got)
	}

	// Control: when the working file was not yet read (empty hash), mayHoldTests
	// falls back to mayHoldTestsInBlob.
	s.files[path] = ""
	got, err = s.mayHoldTests(nil, nil, nil)
	if err != nil {
		t.Fatalf("mayHoldTests fallback failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected unread file without recorded hash to probe via mayHoldTestsInBlob, got %+v", got)
	}
}

func TestInspectDiffBuildsIndexOnceWithinStorageLimit(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	t.Chdir(dir)

	srcOne := paddedPython("def test_one():\n    assert 1 == 1\n\ndef test_one_b():\n    assert 3 == 3\n", 40)
	srcTwo := paddedPython("def test_two():\n    assert 2 == 2\n", 40)
	if err := os.WriteFile("test_one.py", []byte(srcOne), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("test_two.py", []byte(srcTwo), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_one.py", "test_two.py")
	testgit.Run(t, dir, "commit", "-qm", "base")

	// Find the smallest storage limit that fits indexing the repository once.
	opts := Options{Frameworks: frameworks.Builtin(), Workers: 1}
	fitsOnce := func(limit uint64) bool {
		_, err := inspectFactsWithStorage(opts, "test_one.py::test_one", "", "", syntax.NewStorage(limit, syntax.ArrayLimit))
		return err == nil
	}
	if !fitsOnce(syntax.StorageLimit) {
		t.Fatal("probe inspect failed at default storage limit")
	}
	lo, hi := uint64(1), uint64(syntax.StorageLimit)
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		if fitsOnce(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	oneIndexBytes := hi

	// A limit enough for one index (but well below two) must pass diff for both same-file and cross-file pairs.
	fitLimit := oneIndexBytes + oneIndexBytes/4
	for _, pair := range [][2]string{
		{"test_one.py::test_one", "test_one.py::test_one_b"},
		{"test_one.py::test_one", "test_two.py::test_two"},
	} {
		diff, err := inspectFactsDiffWithStorage(opts, pair[0], pair[1], "", "", syntax.NewStorage(fitLimit, syntax.ArrayLimit))
		if err != nil {
			t.Fatalf("inspectFactsDiff(%s, %s) failed with one-index storage limit %d (oneIndex=%d): %v", pair[0], pair[1], fitLimit, oneIndexBytes, err)
		}
		if diff.Left.Target != pair[0] || diff.Right.Target != pair[1] {
			t.Fatalf("unexpected diff sides for %v: %+v", pair, diff)
		}
	}

	// Control: a limit too small for even one index must stop with syntax.ErrStorageLimit.
	if _, err := inspectFactsDiffWithStorage(opts, "test_one.py::test_one", "test_two.py::test_two", "", "", syntax.NewStorage(lo, syntax.ArrayLimit)); !errors.Is(err, syntax.ErrStorageLimit) {
		t.Fatalf("inspectFactsDiff with too-small storage limit %d (oneIndex=%d) err = %v, want %v", lo, oneIndexBytes, err, syntax.ErrStorageLimit)
	}
}
