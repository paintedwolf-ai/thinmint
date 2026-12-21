// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

// Package maintainability measures structural size across thinmint's
// maintained Go code and holds each artifact a change touches to its limit.
package maintainability

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v4"

	"github.com/paintedwolf-ai/thinmint/test/invariants/internal/sizebudget"
)

const policyPath = "test/invariants/maintainability-budgets.yaml"

var suite = sizebudget.Suite{
	Name:       "maintainability",
	PolicyPath: policyPath,
	Categories: map[string]sizebudget.Category{
		"source_files": {
			Unit:     "code lines",
			Measures: "code-bearing lines per production Go file",
			Remedy:   "split by responsibility into smaller files",
		},
		"test_files": {
			Unit:     "code lines",
			Measures: "code-bearing lines per Go test file",
			Remedy:   "split large test files by behavior or subject",
		},
		"source_directories": {
			Unit:     "files",
			Measures: "production Go files per directory",
			Remedy:   "group related files into cohesive subpackages",
		},
		"test_directories": {
			Unit:     "files",
			Measures: "Go test files per directory",
			Remedy:   "keep tests near the package they verify or group helpers cleanly",
		},
		"go_struct_fields": {
			Unit:     "fields",
			Measures: "fields per production Go struct",
			Remedy:   "extract cohesive sub-structs or split responsibilities",
		},
		"go_receiver_methods": {
			Unit:     "methods",
			Measures: "distinct receiver methods per production Go type across its package",
			Remedy:   "split independent capabilities onto separate types or package functions",
		},
		"go_receiver_lines": {
			Unit:     "code lines",
			Measures: "code-bearing lines across all receiver methods of a production Go type",
			Remedy:   "decompose long methods or split independent responsibilities onto separate types",
		},
	},
}

func newMeasurements() sizebudget.Measurements {
	out := sizebudget.Measurements{}
	for name := range suite.Categories {
		out[name] = map[string]int{}
	}
	return out
}

// decodePolicy rejects unknown fields, unknown categories, duplicate keys,
// sizes that are not plain integers, and exceptions without a reason.
func decodePolicy(raw []byte) (sizebudget.Policy, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return sizebudget.Policy{}, fmt.Errorf("decode maintainability budgets: %w", err)
	}
	if len(document.Content) == 0 {
		return sizebudget.Policy{}, fmt.Errorf("maintainability budgets are empty")
	}
	if err := sizebudget.RequireIntegers(document.Content[0]); err != nil {
		return sizebudget.Policy{}, fmt.Errorf("maintainability budgets: %w", err)
	}
	var policy sizebudget.Policy
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&policy); err != nil {
		return sizebudget.Policy{}, fmt.Errorf("decode maintainability budgets: %w", err)
	}
	if err := policy.Validate(suite.CategoryNames()); err != nil {
		return sizebudget.Policy{}, fmt.Errorf("maintainability budgets: %w", err)
	}
	return policy, nil
}

// measureWorkingTree measures the checkout as it stands, tracked or not.
func measureWorkingTree(root string) (*inventory, error) {
	tree, err := openWorkingTree(root)
	if err != nil {
		return nil, err
	}
	sources, err := discoverSources(tree)
	if err != nil {
		return nil, err
	}
	return measure(sources)
}

// measureRevision measures a committed git tree using the same measurement rules.
func measureRevision(root, rev string) (*inventory, error) {
	tree, err := openBaseTree(root, rev)
	if err != nil {
		return nil, err
	}
	sources, err := discoverSources(tree)
	if err != nil {
		return nil, err
	}
	return measure(sources)
}

// touched decides which artifacts a change answers for: files it edited,
// directories it added files to or removed files from, and Go types whose
// declaration or methods it edited.
func touched(inv *inventory, change *sizebudget.ChangeSet) sizebudget.Touched {
	return func(category, id string) bool {
		switch category {
		case "source_directories", "test_directories":
			return change.TouchesDirectory(id)
		case "go_struct_fields":
			return touchesSpans(change, inv.declarations[id])
		case "go_receiver_methods", "go_receiver_lines":
			return touchesSpans(change, inv.methodSpans[id])
		default:
			return change.TouchesFile(id)
		}
	}
}

func touchesSpans(change *sizebudget.ChangeSet, spans []span) bool {
	for _, s := range spans {
		if change.TouchesLines(s.file, s.first, s.last) {
			return true
		}
	}
	return false
}

// artifactSources names the files each artifact is made from.
func artifactSources(inv *inventory) map[string]map[string][]string {
	out := map[string]map[string][]string{}
	for name, artifacts := range inv.measured {
		out[name] = map[string][]string{}
		for id := range artifacts {
			switch name {
			case "go_struct_fields", "go_receiver_methods", "go_receiver_lines":
				out[name][id] = inv.sources[id]
			default:
				out[name][id] = []string{id}
			}
		}
	}
	return out
}

// detail lists the files behind a Go type artifact, whose ID is not a path.
func detail(inv *inventory) func(sizebudget.Finding) []string {
	return func(f sizebudget.Finding) []string {
		var lines []string
		for _, file := range inv.sources[f.ID] {
			lines = append(lines, "source: "+file)
		}
		return lines
	}
}

// findCheckoutRoot locates the repository root containing go.mod.
func findCheckoutRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not find go.mod above %s", dir)
		}
		dir = parent
	}
}
