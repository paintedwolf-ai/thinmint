// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// workingTree lists a checkout's files, tracked or untracked, without following
// symlinks out of the repository tree.
type workingTree struct {
	root   string
	paths  []string
	bodies map[string][]byte
}

func openWorkingTree(root string) (*workingTree, error) {
	raw, err := testgit.Command(root, "ls-files", "--cached", "--others", "--exclude-standard", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("list working tree: %w", err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\x00")
	var paths []string
	if trimmed != "" {
		paths = strings.Split(trimmed, "\x00")
		slices.Sort(paths)
		paths = slices.Compact(paths)
	}
	return &workingTree{root: root, paths: paths}, nil
}

func (w *workingTree) files() []string { return w.paths }

// regular reports whether relative is a regular file inside the tree, rejecting
// symlinks and directories so links are never followed outside the checkout.
func (w *workingTree) regular(relative string) bool {
	if w.bodies != nil {
		_, ok := w.bodies[relative]
		return ok
	}
	parts := strings.Split(relative, "/")
	cur := w.root
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if i < len(parts)-1 && !info.IsDir() {
			return false
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (w *workingTree) read(relative string) ([]byte, error) {
	if w.bodies != nil {
		body, ok := w.bodies[relative]
		if !ok {
			return nil, os.ErrNotExist
		}
		return body, nil
	}
	if !w.regular(relative) {
		return nil, fmt.Errorf("%s is not a regular file inside the checkout", relative)
	}
	return os.ReadFile(filepath.Join(w.root, filepath.FromSlash(relative)))
}
