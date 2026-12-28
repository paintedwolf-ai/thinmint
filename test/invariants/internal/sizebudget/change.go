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
	Base    string
	Lines   map[string][]int
	Added   []string
	Removed []string
	Inspect []string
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
// whether file was added, or whether file is explicitly inspected.
func (c *ChangeSet) TouchesLines(file string, first, last int) bool {
	if c == nil {
		return false
	}
	if matchesInspect(c.Inspect, file) {
		return true
	}
	if slices.Contains(c.Added, file) {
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

	var resolvedHead string
	if headRef != "" {
		resolvedHead, err = resolveCommit(root, headRef)
		if err != nil {
			return nil, fmt.Errorf("resolve budget head %q: %w", headRef, err)
		}
	}

	// 1. Name-status diff for added, deleted, and renamed files.
	nameStatusArgs := []string{
		"-C", root,
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "diff.relative=false",
		"diff",
		"--no-renames",
		"--no-ext-diff",
		"--name-status",
		"-z",
		resolvedBase,
	}
	if resolvedHead != "" {
		nameStatusArgs = append(nameStatusArgs, resolvedHead)
	}
	nameStatusArgs = append(nameStatusArgs, "--")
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
	diffArgs := []string{
		"-C", root,
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.quotepath=false",
		"-c", "diff.noprefix=false",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "diff.relative=false",
		"diff",
		"--no-renames",
		"--no-ext-diff",
		"--no-textconv",
		"--src-prefix=a/",
		"--dst-prefix=b/",
		"--unified=0",
		"--no-color",
		resolvedBase,
	}
	if resolvedHead != "" {
		diffArgs = append(diffArgs, resolvedHead)
	}
	diffArgs = append(diffArgs, "--")
	diffOut, err := exec.Command("git", diffArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --unified=0: %w", err)
	}
	parseUnifiedDiffLines(diffOut, cs.Lines)

	// 3. When comparing against the working tree, include untracked non-ignored files.
	if headRef == "" {
		untrackedOut, err := exec.Command("git", "-C", root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "ls-files", "--others", "--exclude-standard", "-z").Output()
		if err != nil {
			return nil, fmt.Errorf("git ls-files --others: %w", err)
		}
		for _, raw := range bytes.Split(bytes.TrimSuffix(untrackedOut, []byte{0}), []byte{0}) {
			if len(raw) == 0 {
				continue
			}
			cs.Added = append(cs.Added, string(raw))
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
	oldRem, newRem := 0, 0
	for _, rawLine := range strings.Split(string(diff), "\n") {
		if oldRem > 0 || newRem > 0 {
			switch {
			case strings.HasPrefix(rawLine, "-") && oldRem > 0:
				oldRem--
			case strings.HasPrefix(rawLine, "+") && newRem > 0:
				newRem--
			case strings.HasPrefix(rawLine, `\ `):
				// "\ No newline at end of file" does not consume hunk lines.
			}
			continue
		}
		if strings.HasPrefix(rawLine, "diff --git ") {
			currentFile = ""
			continue
		}
		if strings.HasPrefix(rawLine, "+++ ") {
			dest, ok := parseDiffDestPath(rawLine[4:])
			if ok {
				currentFile = dest
			} else {
				currentFile = ""
			}
			continue
		}
		if currentFile == "" || !strings.HasPrefix(rawLine, "@@ ") {
			continue
		}
		// Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@
		oldCount, newStart, newCount, ok := parseHunkHeader(rawLine)
		if !ok {
			continue
		}
		oldRem = oldCount
		newRem = newCount
		if newCount == 0 {
			// Pure deletion hunk: mark the adjacent line so enclosing struct/method
			// declarations are still recognized as touched.
			if newStart > 0 {
				out[currentFile] = append(out[currentFile], newStart)
			}
			continue
		}
		for line := newStart; line < newStart+newCount; line++ {
			out[currentFile] = append(out[currentFile], line)
		}
	}
}

func parseDiffDestPath(raw string) (string, bool) {
	if raw == "/dev/null" {
		return "", false
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		unquoted, ok := unquoteGitPath(raw[1 : len(raw)-1])
		if !ok {
			return "", false
		}
		raw = unquoted
	}
	if !strings.HasPrefix(raw, "b/") {
		return "", false
	}
	return strings.TrimPrefix(raw, "b/"), true
}

// unquoteGitPath decodes Git's C-style quoted path escapes (including 3-digit
// octal byte sequences) into raw path bytes.
func unquoteGitPath(s string) (string, bool) {
	var buf []byte
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			buf = append(buf, s[i])
			continue
		}
		i++
		if i >= len(s) {
			return "", false
		}
		switch s[i] {
		case '\\', '"':
			buf = append(buf, s[i])
		case 'a':
			buf = append(buf, '\a')
		case 'b':
			buf = append(buf, '\b')
		case 'f':
			buf = append(buf, '\f')
		case 'n':
			buf = append(buf, '\n')
		case 'r':
			buf = append(buf, '\r')
		case 't':
			buf = append(buf, '\t')
		case 'v':
			buf = append(buf, '\v')
		default:
			if i+2 >= len(s) || s[i] < '0' || s[i] > '7' || s[i+1] < '0' || s[i+1] > '7' || s[i+2] < '0' || s[i+2] > '7' {
				return "", false
			}
			v, err := strconv.ParseUint(s[i:i+3], 8, 8)
			if err != nil {
				return "", false
			}
			buf = append(buf, byte(v))
			i += 2
		}
	}
	return string(buf), true
}

func parseHunkHeader(rawLine string) (oldCount, newStart, newCount int, ok bool) {
	rest, found := strings.CutPrefix(rawLine, "@@ -")
	if !found {
		return 0, 0, 0, false
	}
	endIdx := strings.Index(rest, " @@")
	if endIdx < 0 {
		return 0, 0, 0, false
	}
	oldPart, newPart, found := strings.Cut(rest[:endIdx], " +")
	if !found {
		return 0, 0, 0, false
	}
	_, oldCount, ok = parseHunkRange(oldPart)
	if !ok {
		return 0, 0, 0, false
	}
	newStart, newCount, ok = parseHunkRange(newPart)
	if !ok {
		return 0, 0, 0, false
	}
	return oldCount, newStart, newCount, true
}

func parseHunkRange(part string) (start, count int, ok bool) {
	startStr, countStr, hasCount := strings.Cut(part, ",")
	start, err := strconv.Atoi(startStr)
	if err != nil {
		return 0, 0, false
	}
	count = 1
	if hasCount {
		count, err = strconv.Atoi(countStr)
		if err != nil {
			return 0, 0, false
		}
	}
	return start, count, true
}
