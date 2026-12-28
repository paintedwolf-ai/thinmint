// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package maintainability

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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
	writeFile(".gitattributes", []byte("pkg/wide.go export-ignore\npkg/subst.go export-subst\n"))
	writeFile("pkg/wide.go", []byte(wideSrc))
	writeFile("pkg/subst.go", []byte(substSrc))
	if err := os.Symlink("wide.go", filepath.Join(dir, "pkg", "link.go")); err != nil {
		t.Fatal(err)
	}
	specialPath := ""
	if runtime.GOOS != "windows" {
		specialPath = "pkg/tab\tname\nline.go"
		writeFile(specialPath, []byte("package pkg\nfunc Special() {}\n"))
	}
	testgit.Run(t, dir, "add", ".")
	testgit.Run(t, dir, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(testgit.Run(t, dir, "rev-parse", "HEAD"))

	tree, err := openBaseTree(dir, base)
	if err != nil {
		t.Fatalf("openBaseTree: %v", err)
	}
	if got := string(tree.bodies["pkg/wide.go"]); got != wideSrc {
		t.Errorf("export-ignore file missing or altered: got %q, want %q", got, wideSrc)
	}
	if got := string(tree.bodies["pkg/subst.go"]); got != substSrc {
		t.Errorf("export-subst file was substituted instead of raw blob: got %q, want %q", got, substSrc)
	}
	if _, leaked := tree.bodies["pkg/link.go"]; leaked {
		t.Errorf("symlink leaked into base tree")
	}
	if specialPath != "" {
		if got := string(tree.bodies[specialPath]); got != "package pkg\nfunc Special() {}\n" {
			t.Errorf("special tab/newline path missing or altered: got %q", got)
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
	for name, payload := range map[string]string{
		"missing object":         "1111111111111111111111111111111111111111 missing\n",
		"wrong oid":              "9999999999999999999999999999999999999999 blob 2\nhi\n",
		"non-blob type":          "1111111111111111111111111111111111111111 tree 2\nhi\n",
		"negative size":          "1111111111111111111111111111111111111111 blob -1\n",
		"short body":             "1111111111111111111111111111111111111111 blob 5\nhi",
		"missing newline delim":  "1111111111111111111111111111111111111111 blob 2\nhiX",
		"truncated second entry": "1111111111111111111111111111111111111111 blob 2\nhi\n",
		"trailing bytes":         "1111111111111111111111111111111111111111 blob 2\nhi\n2222222222222222222222222222222222222222 blob 2\nok\nextra",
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
