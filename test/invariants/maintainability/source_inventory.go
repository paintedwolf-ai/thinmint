// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type source struct {
	Path string
	Test bool
	Body []byte
}

// testDirectories and testNameGlobs classify handwritten test code and test
// helpers using explicit repository structure.
var (
	testDirectories = []string{"test", "tests", "testutil", "testsupport", "testfixture"}
	testNameGlobs   = []string{"*_test.go", "*_testutil.go", "*_testsupport.go"}
)

// generatedGoOutputs lists explicitly declared generated Go outputs.
// Never exempt files by filename pattern or self-declared headers alone.
var generatedGoOutputs = map[string]bool{}

// discoverSources reads maintained Go sources from tree, excluding inert test
// data, examples, vendor trees, symlinks, and explicitly declared generated files.
func discoverSources(tree *workingTree) ([]source, error) {
	var sources []source
	for _, relative := range tree.files() {
		if filepath.Ext(relative) != ".go" {
			continue
		}
		if excludedPath(relative) || generatedGoOutputs[relative] || !tree.regular(relative) {
			continue
		}
		body, err := tree.read(relative)
		if err != nil {
			return nil, fmt.Errorf("read maintained source %s: %w", relative, err)
		}
		sources = append(sources, source{
			Path: relative,
			Test: testPath(relative),
			Body: body,
		})
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("maintainability source inventory is empty")
	}
	return sources, nil
}

// excludedPath drops third-party material and inert fixture/example trees.
func excludedPath(relative string) bool {
	if strings.HasPrefix(relative, "third_party/") || strings.HasPrefix(relative, "examples/") {
		return true
	}
	parts := strings.Split(relative, "/")
	return slices.Contains(parts, "vendor") || slices.Contains(parts, "node_modules") || slices.Contains(parts, "testdata")
}

func testPath(relative string) bool {
	dir := path.Dir(relative)
	if dir != "." {
		for _, part := range strings.Split(dir, "/") {
			if slices.Contains(testDirectories, part) {
				return true
			}
		}
	}
	name := path.Base(relative)
	for _, pattern := range testNameGlobs {
		if matched, _ := path.Match(pattern, name); matched {
			return true
		}
	}
	return false
}
