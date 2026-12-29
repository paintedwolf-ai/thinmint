// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package maintainability

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestOpenBaseTreeIgnoresExportAttributesAndPreservesRawBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	testgit.Run(t, dir, "init", "-q")

	writeFile := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	const substSrc = "package pkg\nconst Rev = \"$Format:%H$\"\n"
	const wideSrc = "package pkg\ntype Wide struct { A, B, C, D, E int }\n"
	const specialSrc = "package pkg\nfunc Special() {}\n"
	writeFile(".gitattributes", []byte("pkg/wide.go export-ignore\npkg/subst.go export-subst\n"))
	writeFile("pkg/wide.go", []byte(wideSrc))
	writeFile("pkg/subst.go", []byte(substSrc))
	if err := os.Symlink("wide.go", filepath.Join(dir, "pkg", "link.go")); err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{".gitattributes", "pkg/subst.go", "pkg/wide.go"}
	specialPath := ""
	if runtime.GOOS != "windows" {
		specialPath = "pkg/tab\tname\nline.go"
		writeFile(specialPath, []byte(specialSrc))
		wantPaths = append(wantPaths, specialPath)
	}
	slices.Sort(wantPaths)
	testgit.Run(t, dir, "add", ".")
	testgit.Run(t, dir, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(testgit.Run(t, dir, "rev-parse", "HEAD"))

	// Mutate working-tree bytes after committing to confirm openBaseTree reads
	// the committed revision rather than the working tree.
	writeFile("pkg/wide.go", []byte("package pkg\ntype Wide struct { Mutated int }\n"))
	writeFile("pkg/subst.go", []byte("package pkg\nconst Rev = \"working\"\n"))

	tree, err := openBaseTree(dir, base)
	if err != nil {
		t.Fatalf("openBaseTree: %v", err)
	}
	gotPaths := slices.Clone(tree.paths)
	slices.Sort(gotPaths)
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Errorf("base tree enumerated paths = %q, want exact regular inventory %q", gotPaths, wantPaths)
	}
	for path, want := range map[string]string{
		"pkg/wide.go":  wideSrc,
		"pkg/subst.go": substSrc,
	} {
		raw, err := tree.read(path)
		if err != nil || string(raw) != want {
			t.Errorf("tree.read(%q) = (%q, %v), want (%q, nil)", path, string(raw), err, want)
		}
	}
	if _, leaked := tree.bodies["pkg/link.go"]; leaked {
		t.Errorf("symlink leaked into base tree")
	}
	if specialPath != "" {
		raw, err := tree.read(specialPath)
		if err != nil || string(raw) != specialSrc {
			t.Errorf("tree.read(%q) = (%q, %v), want (%q, nil)", specialPath, string(raw), err, specialSrc)
		}
	}

	if badTree, err := openBaseTree(dir, "nonexistent-ref-0000"); err == nil || badTree != nil {
		t.Errorf("expected error and nil tree for invalid base ref, got tree=%v err=%v", badTree, err)
	}
}

func TestReadBatchBlobsRejectsMalformedOrShortResponses(t *testing.T) {
	t.Parallel()
	entries := []baseTreeEntry{
		{path: "a.go", oid: "1111111111111111111111111111111111111111"},
		{path: "b.go", oid: "2222222222222222222222222222222222222222"},
	}
	const validFirst = "1111111111111111111111111111111111111111 blob 2\nhi\n"
	const validSecond = "2222222222222222222222222222222222222222 blob 2\nok\n"

	// Valid single-entry and multi-entry controls.
	t.Run("valid single entry", func(t *testing.T) {
		t.Parallel()
		got, err := readBatchBlobs(bytes.NewBufferString(validFirst), entries[:1])
		if err != nil || len(got) != 1 || string(got["a.go"]) != "hi" {
			t.Fatalf("valid single entry = (%v, %v), want {a.go: hi}", got, err)
		}
	})
	t.Run("valid multiple entries", func(t *testing.T) {
		t.Parallel()
		got, err := readBatchBlobs(bytes.NewBufferString(validFirst+validSecond), entries)
		if err != nil || len(got) != 2 || string(got["a.go"]) != "hi" || string(got["b.go"]) != "ok" {
			t.Fatalf("valid multiple entries = (%v, %v), want {a.go: hi, b.go: ok}", got, err)
		}
	})

	// Single-fault negatives: complete valid first record followed by a second
	// record with only the tested field malformed (no competing EOF on record 2).
	for name, payload := range map[string]string{
		"missing object":         validFirst + "2222222222222222222222222222222222222222 missing\n",
		"wrong oid":              validFirst + "9999999999999999999999999999999999999999 blob 2\nok\n",
		"non-blob type":          validFirst + "2222222222222222222222222222222222222222 tree 2\nok\n",
		"negative size":          validFirst + "2222222222222222222222222222222222222222 blob -1\n",
		"short body":             validFirst + "2222222222222222222222222222222222222222 blob 5\nok",
		"missing newline delim":  validFirst + "2222222222222222222222222222222222222222 blob 2\nokX",
		"truncated second entry": validFirst,
		"trailing bytes":         validFirst + validSecond + "extra",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := readBatchBlobs(bytes.NewBufferString(payload), entries)
			if err == nil || got != nil {
				t.Errorf("%s: expected error and nil map (no partial credit), got map=%v err=%v", name, got, err)
			}
		})
	}
	if _, err := parseLSTreeRegular([]byte("100644 blob abc\tfile.go")); err == nil {
		t.Errorf("expected error for unterminated ls-tree -z output")
	}
}
