// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package maintainability

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/invariants/internal/sizebudget"
)

const changeSetAccuracyPolicy = `limits:
  source_files: {warn: 8, limit: 15}
  test_files: {warn: 8}
  source_directories: {warn: 2, limit: 6}
  test_directories: {warn: 2, limit: 6}
  go_struct_fields: {warn: 2, limit: 4}
  go_receiver_methods: {warn: 2, limit: 4}
  go_receiver_lines: {warn: 8, limit: 15}
exceptions: {}
`

func setupChangeSetAccuracyRepo(t *testing.T, files map[string]string, gitConfig map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	for key, val := range gitConfig {
		gitRun(t, dir, "config", key, val)
	}
	baseFiles := map[string]string{policyPath: changeSetAccuracyPolicy}
	for k, v := range files {
		baseFiles[k] = v
	}
	writeFixture(t, dir, baseFiles)
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	baseSHA := gitRun(t, dir, "rev-parse", "HEAD")

	cleanOut, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
	if err != nil {
		t.Fatalf("clean control error: %v", err)
	}
	if len(cleanOut.Failures) != 0 {
		t.Fatalf("clean control failed unexpectedly: %+v", cleanOut.Failures)
	}
	return dir, baseSHA
}

// TestStructuralBudgetsChangeSetAccuracyAtGrowthGate verifies change-set path
// attribution and addition span ownership directly at the growth gate.
func TestStructuralBudgetsChangeSetAccuracyAtGrowthGate(t *testing.T) {
	t.Parallel()

	t.Run("tracked edit outside declaration stays unrelated", func(t *testing.T) {
		t.Parallel()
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
		dir, baseSHA := setupChangeSetAccuracyRepo(t, map[string]string{
			"pkg/tracked.go": trackedWithLegacyStruct,
		}, nil)

		writeFixture(t, dir, map[string]string{
			"pkg/tracked.go": strings.Replace(trackedWithLegacyStruct, "return 1", "return 2", 1),
		})
		out, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
		if err != nil {
			t.Fatalf("helper edit check error: %v", err)
		}
		if len(out.Failures) != 0 {
			t.Fatalf("tracked edit outside LegacyStruct unexpectedly failed: %+v", out.Failures)
		}
	})

	t.Run("custom diff prefixes and quoted paths", func(t *testing.T) {
		t.Parallel()
		dir, baseSHA := setupChangeSetAccuracyRepo(t, map[string]string{
			"pkg/legacy.go":   generateGoFile("pkg", "Legacy", 18),   // 22 lines > limit 15 (unchanged control)
			"b/pkg/legacy.go": generateGoFile("bpkg", "BLegacy", 18), // 22 lines > limit 15
			"pkg/café.go":     generateGoFile("pkg", "Cafe", 18),     // 22 lines > limit 15
		}, map[string]string{
			"diff.noprefix":       "true",
			"diff.mnemonicPrefix": "true",
			"core.quotepath":      "true",
		})

		writeFixture(t, dir, map[string]string{
			"b/pkg/legacy.go": generateGoFile("bpkg", "BLegacy", 20), // grew 22 -> 24
			"pkg/café.go":     generateGoFile("pkg", "Cafe", 20),     // grew 22 -> 24
		})
		out, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
		if err != nil {
			t.Fatalf("prefix/quoted growth check error: %v", err)
		}
		failedFiles := map[string]bool{}
		for _, f := range out.Failures {
			if f.Category == "source_files" && f.Kind == sizebudget.OverLimit {
				failedFiles[f.ID] = true
			}
		}
		if !failedFiles["b/pkg/legacy.go"] || !failedFiles["pkg/café.go"] {
			t.Fatalf("expected over_limit for b/pkg/legacy.go and pkg/café.go, got failures=%+v", out.Failures)
		}
		if failedFiles["pkg/legacy.go"] {
			t.Fatalf("unchanged control pkg/legacy.go was misattributed as failing: %+v", out.Failures)
		}
	})

	t.Run("untracked staged and committed additions", func(t *testing.T) {
		t.Parallel()
		dir, baseSHA := setupChangeSetAccuracyRepo(t, map[string]string{
			"pkg/base.go": generateGoFile("pkg", "Base", 3),
		}, nil)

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

		expectWideFailure := func(stage, head string) {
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
	})

	t.Run("gitattributes suppressed Go text remains attributable at growth gate", func(t *testing.T) {
		t.Parallel()
		dir, baseSHA := setupChangeSetAccuracyRepo(t, map[string]string{
			".gitattributes":   "*.go -diff\n*.bin binary\n",
			"pkg/legacy.go":    generateGoFile("pkg", "Legacy", 18),    // 22 lines > limit 15
			"pkg/unchanged.go": generateGoFile("pkg", "Unchanged", 18), // 22 lines > limit 15 (untouched control)
			"assets/blob.bin":  "\x00\x01\x02\n",
		}, nil)

		writeFixture(t, dir, map[string]string{
			"pkg/legacy.go":   generateGoFile("pkg", "Legacy", 20), // grew 22 -> 24
			"assets/blob.bin": "\x00\x01\x02\n\x00\x03\n",
		})
		out, err := runBudgetCheck(checkConfig{Root: dir, Base: baseSHA, Enforce: true})
		if err != nil {
			t.Fatalf("suppressed Go growth check error: %v", err)
		}
		var got []string
		for _, f := range out.Failures {
			got = append(got, fmt.Sprintf("%s:%s:%s", f.Kind, f.Category, f.ID))
		}
		slices.Sort(got)
		want := []string{"over_limit:source_files:pkg/legacy.go"}
		if !slices.Equal(got, want) {
			t.Fatalf("failures = %v, want %v", got, want)
		}
	})
}
