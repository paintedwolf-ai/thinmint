// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// diffSuppressedGoText re-diffs modified Go files whose hunks were omitted from
// the default unified diff (for example by .gitattributes -diff or binary),
// scoping forced --text strictly to validated UTF-8, NUL-free Go source blobs
// so arbitrary binaries are never read as source.
func diffSuppressedGoText(root, base, head string, baseDiffArgs, modifiedGo []string, out map[string][]int) error {
	var candidates []string
	for _, file := range modifiedGo {
		if len(out[file]) > 0 {
			continue
		}
		ok, err := isValidTextPair(root, base, head, file)
		if err != nil {
			return err
		}
		if ok {
			candidates = append(candidates, ":(literal)"+file)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	args := make([]string, 0, len(baseDiffArgs)+1+len(candidates))
	inserted := false
	for _, a := range baseDiffArgs {
		args = append(args, a)
		if !inserted && a == "diff" {
			args = append(args, "--text")
			inserted = true
		}
	}
	args = append(args, candidates...)
	diffOut, err := testgit.Command(root, args...).Output()
	if err != nil {
		return fmt.Errorf("git diff --text --unified=0: %w", err)
	}
	parseUnifiedDiffLines(diffOut, out)
	return nil
}

func isValidTextPair(root, base, head, rel string) (bool, error) {
	baseRaw, err := readGitBlob(root, base, rel)
	if err != nil {
		return false, err
	}
	if !isTextBytes(baseRaw) {
		return false, nil
	}
	var targetRaw []byte
	if head != "" {
		targetRaw, err = readGitBlob(root, head, rel)
	} else {
		targetRaw, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	}
	if err != nil {
		return false, err
	}
	return isTextBytes(targetRaw), nil
}

func readGitBlob(root, rev, rel string) ([]byte, error) {
	out, err := testgit.Command(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "cat-file", "blob", rev+":"+rel).Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file blob %s:%s: %w", rev, rel, err)
	}
	return out, nil
}

func isTextBytes(raw []byte) bool {
	return bytes.IndexByte(raw, 0) < 0 && utf8.Valid(raw)
}
