// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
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

	// 1. Raw mode diff for regular-file membership transitions and modified files.
	rawArgs := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "diff.relative=false",
		"diff",
		"--no-renames",
		"--no-ext-diff",
		"--raw",
		"-z",
		resolvedBase,
	}
	if resolvedHead != "" {
		rawArgs = append(rawArgs, resolvedHead)
	}
	rawArgs = append(rawArgs, "--")
	rawOut, err := testgit.Command(root, rawArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --raw: %w", err)
	}
	regularModified := map[string]bool{}
	var modifiedGo []string
	fields := bytes.Split(bytes.TrimSuffix(rawOut, []byte{0}), []byte{0})
	for i := 0; i+1 < len(fields); i += 2 {
		oldMode, newMode, ok := parseRawModes(string(fields[i]))
		file := string(fields[i+1])
		if !ok || file == "" {
			continue
		}
		oldReg, newReg := isRegularGitMode(oldMode), isRegularGitMode(newMode)
		switch {
		case !oldReg && newReg:
			cs.Added = append(cs.Added, file)
		case oldReg && !newReg:
			cs.Removed = append(cs.Removed, file)
		case oldReg && newReg:
			regularModified[file] = true
			if strings.HasSuffix(file, ".go") {
				modifiedGo = append(modifiedGo, file)
			}
		}
	}

	// 2. Unified-0 diff for exact changed line numbers in head/working tree.
	diffArgs := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.quotepath=false",
		"-c", "diff.noprefix=false",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "diff.relative=false",
		"-c", "diff.interHunkContext=0",
		"diff",
		"--no-renames",
		"--no-ext-diff",
		"--no-textconv",
		"--src-prefix=a/",
		"--dst-prefix=b/",
		"--unified=0",
		"--inter-hunk-context=0",
		"--no-color",
		resolvedBase,
	}
	if resolvedHead != "" {
		diffArgs = append(diffArgs, resolvedHead)
	}
	diffArgs = append(diffArgs, "--")
	diffOut, err := testgit.Command(root, diffArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --unified=0: %w", err)
	}
	parseUnifiedDiffLines(diffOut, cs.Lines)
	for file := range cs.Lines {
		if !regularModified[file] {
			delete(cs.Lines, file)
		}
	}
	if err := diffSuppressedGoText(root, resolvedBase, resolvedHead, diffArgs, modifiedGo, cs.Lines); err != nil {
		return nil, err
	}

	// 3. When comparing against the working tree, include untracked regular non-ignored files.
	if headRef == "" {
		untrackedOut, err := testgit.Command(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "ls-files", "--others", "--exclude-standard", "-z").Output()
		if err != nil {
			return nil, fmt.Errorf("git ls-files --others: %w", err)
		}
		for _, raw := range bytes.Split(bytes.TrimSuffix(untrackedOut, []byte{0}), []byte{0}) {
			if len(raw) == 0 {
				continue
			}
			rel := string(raw)
			regular, err := isRegularWorkingPath(root, rel)
			if err != nil {
				return nil, err
			}
			if regular {
				cs.Added = append(cs.Added, rel)
			}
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

func parseRawModes(header string) (oldMode, newMode string, ok bool) {
	trimmed, found := strings.CutPrefix(header, ":")
	if !found {
		return "", "", false
	}
	parts := strings.Fields(trimmed)
	if len(parts) < 5 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func isRegularGitMode(mode string) bool {
	return mode == "100644" || mode == "100755"
}

func resolveCommit(root, rev string) (string, error) {
	out, err := testgit.Command(root, "rev-parse", "--verify", rev+"^{commit}").Output()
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
	oldRem, newRem, curNewLine := 0, 0, 0
	for _, rawLine := range strings.Split(string(diff), "\n") {
		if oldRem > 0 || newRem > 0 {
			switch {
			case strings.HasPrefix(rawLine, " ") && oldRem > 0 && newRem > 0:
				oldRem--
				newRem--
				curNewLine++
			case strings.HasPrefix(rawLine, "-") && oldRem > 0:
				oldRem--
			case strings.HasPrefix(rawLine, "+") && newRem > 0:
				if currentFile != "" {
					out[currentFile] = append(out[currentFile], curNewLine)
				}
				newRem--
				curNewLine++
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
		curNewLine = newStart
		if newCount == 0 {
			// Pure deletion hunk: mark the adjacent line so enclosing struct/method
			// declarations are still recognized as touched.
			if newStart > 0 {
				out[currentFile] = append(out[currentFile], newStart)
			}
		}
	}
}

func parseDiffDestPath(raw string) (string, bool) {
	// Git appends a trailing tab separator to unquoted diff path headers
	// containing spaces; strip it before decoding or stripping the dst prefix.
	raw = strings.TrimSuffix(raw, "\t")
	if raw == "/dev/null" {
		return "", false
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		unquoted, err := strconv.Unquote(raw)
		if err != nil {
			return "", false
		}
		raw = unquoted
	}
	dest, ok := strings.CutPrefix(raw, "b/")
	if !ok {
		return "", false
	}
	return dest, true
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
