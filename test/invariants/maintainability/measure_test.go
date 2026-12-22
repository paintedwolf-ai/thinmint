// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func writeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for relative, body := range files {
		full := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("create fixture directory: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", relative, err)
		}
	}
}

// fixtureTree lists a fixture directory the way a working tree lists its files.
func fixtureTree(t *testing.T, root string) *workingTree {
	t.Helper()
	tree := &workingTree{root: root}
	err := filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, full)
		if err != nil {
			return err
		}
		tree.paths = append(tree.paths, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		t.Fatalf("walk fixture: %v", err)
	}
	slices.Sort(tree.paths)
	return tree
}

func TestMaintainabilitySourceClassification(t *testing.T) {
	t.Parallel()
	for _, relative := range []string{"internal/graph/lower.go", "internal/engine/generated.go", "main.go"} {
		if excludedPath(relative) {
			t.Errorf("handwritten path excluded: %s", relative)
		}
	}
	for _, relative := range []string{
		"third_party/library/main.go",
		"vendor/pkg/a.go",
		"internal/graph/testdata/broken.go",
		"examples/go/basic_test.go",
	} {
		if !excludedPath(relative) {
			t.Errorf("vendor, testdata, or example path included: %s", relative)
		}
	}
	for _, relative := range []string{
		"internal/graph/lower_test.go",
		"test/invariants/corpus.go",
		"test/invariants/readonly/family.go",
		"internal/testutil/helpers.go",
	} {
		if !testPath(relative) {
			t.Errorf("test or test helper classified as production: %s", relative)
		}
	}
	for _, relative := range []string{
		"internal/graph/lower.go",
		"main.go",
		"internal/engine/scan.go",
		"internal/engine/foo_testsupport.go",
		"internal/engine/foo_testutil.go",
	} {
		if testPath(relative) {
			t.Errorf("production classified as test: %s", relative)
		}
	}
}

func TestMaintainabilityNeverFollowsSymlinksOutOfTree(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.go")
	if err := os.WriteFile(outsideFile, []byte("package secret\nfunc X() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"pkg/real.go": "package pkg\nfunc Real() {}\n",
	})
	if err := os.Symlink(outsideFile, filepath.Join(root, "pkg", "link.go")); err != nil {
		t.Fatalf("create file symlink: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked_dir")); err != nil {
		t.Fatalf("create dir symlink: %v", err)
	}
	tree := &workingTree{
		root:  root,
		paths: []string{"linked_dir/secret.go", "pkg/link.go", "pkg/real.go"},
	}
	sources, err := discoverSources(tree)
	if err != nil {
		t.Fatalf("discoverSources: %v", err)
	}
	if len(sources) != 1 || sources[0].Path != "pkg/real.go" {
		t.Fatalf("expected only pkg/real.go, got %+v", sources)
	}
}

func TestMaintainabilityCodeBearingLines(t *testing.T) {
	t.Parallel()
	body := "package p\n\n// comment-only line\n/* block\ncomment */\nvar value = `first\n\n// inside raw string\nlast` // trailing comment\n"
	src := source{Path: "fixture.go", Body: []byte(body), Test: true}
	inv, err := measure([]source{src})
	if err != nil {
		t.Fatalf("measure code-bearing lines: %v", err)
	}
	// Line 1: package p
	// Lines 6-9: raw string literal spanning 4 lines (including blank line 7 and comment-like line 8)
	if got := inv.measured["test_files"]["fixture.go"]; got != 5 {
		t.Fatalf("code-bearing lines = %d, want 5", got)
	}
}

func TestMaintainabilityParseFailuresAreErrors(t *testing.T) {
	t.Parallel()
	src := source{Path: "broken.go", Body: []byte("package p\nfunc broken(")}
	if _, err := measure([]source{src}); err == nil {
		t.Fatal("malformed Go file passed")
	}
}

func TestMaintainabilityGoTypesAggregateAcrossFilesAndGenerics(t *testing.T) {
	t.Parallel()
	sources := []source{
		{Path: "feature/linux.go", Body: []byte("//go:build linux\n\npackage feature\nfunc (m *Manager) Platform() {}\n")},
		{Path: "feature/other.go", Body: []byte("//go:build !linux\n\npackage feature\nfunc (m *Manager) Platform() {\n\t_ = m\n}\n")},
		{Path: "feature/types.go", Body: []byte("package feature\ntype Alias = Manager\ntype Manager struct { A, B int; *Embedded }\ntype Embedded struct{}\nfunc (m *Manager) Common() {}\nfunc (m (Manager)) Paren() {}\ntype Box[T any, U any] struct { V T; W U }\nfunc (b *Box[T, U]) Get() T { return b.V }\n")},
	}
	want := map[string]map[string]int{
		"go_struct_fields":    {"feature/feature.Manager": 3, "feature/feature.Embedded": 0, "feature/feature.Box": 2},
		"go_receiver_methods": {"feature/feature.Manager": 3, "feature/feature.Box": 1},
		"go_receiver_lines":   {"feature/feature.Manager": 6, "feature/feature.Box": 1},
		"source_directories":  {"feature": 3},
	}
	inv, err := measure(sources)
	if err != nil {
		t.Fatalf("aggregate receivers: %v", err)
	}
	for name, artifacts := range want {
		if !reflect.DeepEqual(inv.measured[name], artifacts) {
			t.Errorf("%s = %v, want %v", name, inv.measured[name], artifacts)
		}
	}
	if files := inv.sources["feature/feature.Manager"]; !reflect.DeepEqual(files, []string{"feature/linux.go", "feature/other.go", "feature/types.go"}) {
		t.Errorf("Manager sources = %v", files)
	}
	sources[0].Path = "feature/relocated.go"
	moved, err := measure(sources)
	if err != nil {
		t.Fatalf("measure relocated method: %v", err)
	}
	if !reflect.DeepEqual(moved.measured["go_receiver_lines"], inv.measured["go_receiver_lines"]) {
		t.Fatal("moving a method between files changed its type's measurement")
	}
}
