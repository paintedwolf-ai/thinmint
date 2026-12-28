// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// openBaseTree reads a committed git tree so the base revision is measured with
// the current measurement rules. Only regular files are included (symlinks are skipped).
func openBaseTree(root, base string) (*workingTree, error) {
	raw, err := testgit.Command(root, "archive", base).Output()
	if err != nil {
		return nil, fmt.Errorf("archive budget base %q: %w", base, err)
	}
	tree := &workingTree{root: root, bodies: map[string][]byte{}}
	archive := tar.NewReader(bytes.NewReader(raw))
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read budget base %q: %w", base, err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		tree.paths = append(tree.paths, header.Name)
		body, err := io.ReadAll(archive)
		if err != nil {
			return nil, fmt.Errorf("read budget base file %s: %w", header.Name, err)
		}
		tree.bodies[header.Name] = body
	}
	slices.Sort(tree.paths)
	return tree, nil
}
