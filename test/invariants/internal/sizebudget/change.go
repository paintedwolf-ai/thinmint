// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"bytes"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
)

// ChangeSet describes what a change touched relative to a git base commit.
type ChangeSet struct {
	Base    string           `json:"base"`
	Lines   map[string][]int `json:"lines,omitempty"`
	Added   []string         `json:"added,omitempty"`
	Removed []string         `json:"removed,omitempty"`
	Inspect []string         `json:"inspect,omitempty"`
}

// TouchesFile reports whether the change edited, added, or explicitly inspects file.
func (c *ChangeSet) TouchesFile(file string) bool {
	if c == nil {
		return false
	}
	if len(c.Lines[file]) > 0 {
		return true
	}
	if slices.Contains(c.Added, file) {
		return true
	}
	return matchesInspect(c.Inspect, file)
}

// TouchesLines reports whether any edited line in file falls in [first, last],
// or whether file is explicitly inspected.
func (c *ChangeSet) TouchesLines(file string, first, last int) bool {
	if c == nil {
		return false
	}
	if matchesInspect(c.Inspect, file) {
		return true
	}
	for _, line := range c.Lines[file] {
		if line >= first && line <= last {
			return true
		}
	}
	return false
}

// TouchesDirectory reports whether the change added or removed a file directly
// in dir, or explicitly inspects dir or an ancestor of dir.
func (c *ChangeSet) TouchesDirectory(dir string) bool {
	if c == nil {
		return false
	}
	if matchesInspect(c.Inspect, dir) {
		return true
	}
	for _, file := range c.Added {
		if path.Dir(file) == dir {
			return true
		}
	}
	for _, file := range c.Removed {
		if path.Dir(file) == dir {
			return true
		}
	}
	return false
}

// TouchesAny reports whether any path in paths or under any directory in paths
// was edited, added, removed, or inspected.
func (c *ChangeSet) TouchesAny(paths []string) bool {
	if c == nil {
		return false
	}
	for _, p := range paths {
		for file := range c.Lines {
			if pathWithin(file, p) {
				return true
			}
		}
		for _, file := range c.Added {
			if pathWithin(file, p) {
				return true
			}
		}
		for _, file := range c.Removed {
			if pathWithin(file, p) {
				return true
			}
		}
		if matchesInspect(c.Inspect, p) {
			return true
		}
	}
	return false
}

func matchesInspect(inspect []string, target string) bool {
	for _, p := range inspect {
		clean := strings.TrimSuffix(path.Clean(p), "/")
		if clean == "." || clean == "all" {
			return true
		}
		if pathWithin(target, clean) {
			return true
		}
	}
	return false
}

func pathWithin(candidate, prefix string) bool {
	return candidate == prefix || strings.HasPrefix(candidate, prefix+"/")
}

// ComputeChangeSet computes the diff between base and either headRef (when
// non-empty) or the current working tree (including untracked non-ignored files).
func ComputeChangeSet(root, base, headRef string, inspect []string) (*ChangeSet, error) {
	if strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("budget base revision is required")
	}
	resolvedBase, err := resolveCommit(root, base)
	if err != nil {
		return nil, fmt.Errorf("resolve budget base %q: %w", base, err)
	}
	cs := &ChangeSet{
		Base:    resolvedBase,
		Lines:   map[string][]int{},
		Inspect: cleanInspect(inspect),
	}

	// 1. Name-status diff for added, deleted, and renamed files.
	nameStatusArgs := []string{"-C", root, "diff", "--no-renames", "--name-status", "-z", resolvedBase}
	if headRef != "" {
		resolvedHead, err := resolveCommit(root, headRef)
		if err != nil {
			return nil, fmt.Errorf("resolve budget head %q: %w", headRef, err)
		}
		nameStatusArgs = append(nameStatusArgs, resolvedHead)
	}
	nsOut, err := exec.Command("git", nameStatusArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --name-status: %w", err)
	}
	fields := bytes.Split(bytes.TrimSuffix(nsOut, []byte{0}), []byte{0})
	for i := 0; i+1 < len(fields); i += 2 {
		status := string(fields[i])
		file := string(fields[i+1])
		if file == "" {
			continue
		}
		switch status {
		case "A":
			cs.Added = append(cs.Added, file)
		case "D":
			cs.Removed = append(cs.Removed, file)
		}
	}

	// 2. Unified-0 diff for exact changed line numbers in head/working tree.
	diffArgs := []string{"-C", root, "diff", "--no-renames", "--unified=0", "--no-color", resolvedBase}
	if headRef != "" {
		diffArgs = append(diffArgs, headRef)
	}
	diffOut, err := exec.Command("git", diffArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --unified=0: %w", err)
	}
	parseUnifiedDiffLines(diffOut, cs.Lines)

	// 3. When comparing against the working tree, include untracked non-ignored files.
	if headRef == "" {
		untrackedOut, err := exec.Command("git", "-C", root, "ls-files", "--others", "--exclude-standard", "-z").Output()
		if err != nil {
			return nil, fmt.Errorf("git ls-files --others: %w", err)
		}
		for _, raw := range bytes.Split(bytes.TrimSuffix(untrackedOut, []byte{0}), []byte{0}) {
			if len(raw) == 0 {
				continue
			}
			file := string(raw)
			cs.Added = append(cs.Added, file)
			// Mark line 1 so TouchesFile and line-1 spans fire; full-file checks also match Added.
			cs.Lines[file] = append(cs.Lines[file], 1)
		}
	}

	slices.Sort(cs.Added)
	cs.Added = slices.Compact(cs.Added)
	slices.Sort(cs.Removed)
	cs.Removed = slices.Compact(cs.Removed)
	for file, lines := range cs.Lines {
		slices.Sort(lines)
		cs.Lines[file] = slices.Compact(lines)
	}
	return cs, nil
}

func resolveCommit(root, rev string) (string, error) {
	out, err := exec.Command("git", "-C", root, "rev-parse", "--verify", rev+"^{commit}").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func cleanInspect(inspect []string) []string {
	var out []string
	for _, raw := range inspect {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// parseUnifiedDiffLines extracts new-side changed line numbers from git diff -U0 output.
func parseUnifiedDiffLines(diff []byte, out map[string][]int) {
	var currentFile string
	for _, rawLine := range strings.Split(string(diff), "\n") {
		if strings.HasPrefix(rawLine, "+++ b/") {
			currentFile = strings.TrimPrefix(rawLine, "+++ b/")
			continue
		}
		if strings.HasPrefix(rawLine, "+++ /dev/null") {
			currentFile = ""
			continue
		}
		if currentFile == "" || !strings.HasPrefix(rawLine, "@@ ") {
			continue
		}
		// Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@
		plusIdx := strings.Index(rawLine, " +")
		if plusIdx < 0 {
			continue
		}
		rest := rawLine[plusIdx+2:]
		endIdx := strings.Index(rest, " @@")
		if endIdx < 0 {
			continue
		}
		hunk := rest[:endIdx]
		startStr, countStr, hasCount := strings.Cut(hunk, ",")
		start, err := strconv.Atoi(startStr)
		if err != nil {
			continue
		}
		count := 1
		if hasCount {
			count, err = strconv.Atoi(countStr)
			if err != nil {
				continue
			}
		}
		if count == 0 {
			// Pure deletion hunk: mark the adjacent line so enclosing struct/method
			// declarations are still recognized as touched.
			if start > 0 {
				out[currentFile] = append(out[currentFile], start)
			}
			continue
		}
		for line := start; line < start+count; line++ {
			out[currentFile] = append(out[currentFile], line)
		}
	}
}
