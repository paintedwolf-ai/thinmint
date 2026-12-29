package engine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
		st := syntax.NewStorageWithArrayLimit(syntax.StorageLimit, uintptr(limit))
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

func hasRule(rep *Report, id string) bool {
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == id {
				return true
			}
		}
	}
	return false
}

func TestPerFileArrayLimitDependencyAndUnknownImport(t *testing.T) {
	testgit.IsolateProcess(t)
	plan := compileBuiltinPlan(t)
	dir := t.TempDir()
	t.Chdir(dir)

	const testSrc = "from dep import helper\n\ndef test_app():\n    s = helper()\n    assert s.startswith(\"\")\n"
	depSrc := paddedPython("def helper():\n    return \"ok\"\n", 120)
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
	full, err := scan(plan, opts, syntax.NewStorage(syntax.StorageLimit), graph.FileLimit)
	if err != nil {
		t.Fatalf("full scan failed: %v", err)
	}
	if !hasRule(full, "T405") {
		t.Fatalf("expected full scan to report T405 via dep.helper, got groups=%+v", full.Groups)
	}

	limit := arrayLimitBetween(t, "dep.py", testSrc, depSrc)
	rep, err := scan(plan, opts, syntax.NewStorageWithArrayLimit(syntax.StorageLimit, limit), graph.FileLimit)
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
	if hasRule(rep, "T405") {
		t.Fatalf("refused dependency import was resolved instead of staying unknown")
	}
	if rep.Run.Unresolved == 0 {
		t.Fatalf("expected unresolved count > 0 for import from refused dependency, got %+v", rep.Run)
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
	rep, err := scan(&query.Plan{}, opts, syntax.NewStorageWithArrayLimit(syntax.StorageLimit, limit), graph.FileLimit)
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
	dir := t.TempDir()
	t.Chdir(dir)

	const smallSrc = "def test_case():\n    assert True\n"
	bigSrc := paddedPython("def test_case():\n    assert True\n", 120)
	if err := os.WriteFile("test_case.py", []byte(bigSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "init", "-q")
	testgit.Run(t, dir, "add", "test_case.py")
	testgit.Run(t, dir, "commit", "-qm", "base")
	if err := os.WriteFile("test_case.py", []byte(smallSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	limit := arrayLimitBetween(t, "test_case.py", smallSrc, bigSrc)
	opts := Options{Frameworks: frameworks.Builtin(), Severity: "low", Workers: 1, Base: "HEAD"}
	rep, err := scan(&query.Plan{}, opts, syntax.NewStorageWithArrayLimit(syntax.StorageLimit, limit), graph.FileLimit)
	if err != nil {
		t.Fatalf("changed scan aborted on base-only array limit: %v", err)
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
}
