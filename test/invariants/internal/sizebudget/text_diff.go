// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// diffSuppressedGoText re-diffs modified regular Go files whose hunks were
// omitted from the default unified diff (for example by .gitattributes -diff or
// binary), scoping forced --text strictly to validated UTF-8, NUL-free regular
// Go source files so symlinks and binaries are never read as source.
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
	baseReg, err := isRegularTreeEntry(root, base, rel)
	if err != nil {
		return false, err
	}
	if !baseReg {
		return false, nil
	}
	baseRaw, err := readGitBlob(root, base, rel)
	if err != nil {
		return false, err
	}
	if !isTextBytes(baseRaw) {
		return false, nil
	}
	var targetRaw []byte
	if head != "" {
		headReg, err := isRegularTreeEntry(root, head, rel)
		if err != nil {
			return false, err
		}
		if !headReg {
			return false, nil
		}
		targetRaw, err = readGitBlob(root, head, rel)
		if err != nil {
			return false, err
		}
	} else {
		var ok bool
		targetRaw, ok, err = readRegularWorkingFile(root, rel)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return isTextBytes(targetRaw), nil
}

func isRegularTreeEntry(root, rev, rel string) (bool, error) {
	out, err := testgit.Command(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "ls-tree", "-z", rev, "--", ":(literal)"+rel).Output()
	if err != nil {
		return false, fmt.Errorf("git ls-tree %s %s: %w", rev, rel, err)
	}
	trimmed := bytes.TrimSuffix(out, []byte{0})
	if len(trimmed) == 0 {
		return false, nil
	}
	meta, _, ok := strings.Cut(string(trimmed), "\t")
	if !ok {
		return false, nil
	}
	parts := strings.Fields(meta)
	if len(parts) < 3 {
		return false, nil
	}
	return isRegularGitMode(parts[0]), nil
}

// isRegularWorkingPath checks every parent segment and the leaf under root via
// rooted Lstat so symlinks (in-root, out-of-tree, or dangling) are rejected
// before any file open.
func isRegularWorkingPath(root, rel string) (bool, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer r.Close()
	_, ok, err := lstatRegularInRoot(r, rel)
	return ok, err
}

func lstatRegularInRoot(r *os.Root, rel string) (os.FileInfo, bool, error) {
	parts := strings.Split(rel, "/")
	cur := ""
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, false, nil
		}
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		info, err := r.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, false, nil
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return nil, false, nil
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, false, nil
		}
		return info, true, nil
	}
	return nil, false, nil
}

// readRegularWorkingFile verifies regular-file membership via rooted Lstat on
// all path segments, then opens the file under root and checks regularity on
// the opened descriptor before reading. Genuine regular-file errors propagate.
func readRegularWorkingFile(root, rel string) ([]byte, bool, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	leafInfo, ok, err := lstatRegularInRoot(r, rel)
	if err != nil || !ok {
		return nil, false, err
	}
	f, err := r.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	openedInfo, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !openedInfo.Mode().IsRegular() || !os.SameFile(leafInfo, openedInfo) {
		return nil, false, nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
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
