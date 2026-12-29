package core

import (
	"fmt"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// FileResult is the single-file analysis output, including recognized checks
// so tests and callers can prove a quiet file was actually read.
type FileResult struct {
	Path     string
	Checks   []Check
	Findings []Finding
	Unread   *Unread
}

// ScanBytes parses and analyzes a single test file in memory.
func ScanBytes(plan *query.Plan, path string, surface *language.Surface, src []byte) FileResult {
	return ScanBytesWithConfig(plan, path, surface, src, WebConfig{})
}

// ScanBytesWithConfig parses and analyzes a single test file with optional
// project-level JS/TS test runner configuration (for importless jest/vitest).
func ScanBytesWithConfig(plan *query.Plan, path string, surface *language.Surface, src []byte, webCfg WebConfig) FileResult {
	return scanBytesInternal(plan, path, surface, src, webCfg, true, true)
}

func scanBytesInternal(plan *query.Plan, path string, surface *language.Surface, src []byte, webCfg WebConfig, suppressLoss, reportNoCheck bool) FileResult {
	tree, err := syntax.Parse(path, surface, src)
	if err != nil {
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: fmt.Sprintf("not judged: parse error: %v", err), NotJudged: true},
		}
	}
	var checks []Check
	switch surface.Name {
	case "py":
		checks = extractPythonChecks(tree)
	case "go":
		checks = extractGoChecks(tree)
	case "js", "ts", "tsx":
		checks = extractWebChecks(tree, surface.Name, webCfg)
	case "rs":
		checks = extractRustChecks(tree)
	default:
		if !reportNoCheck {
			return FileResult{Path: path}
		}
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: ReasonNoCheckRecognized},
		}
	}
	if suppressLoss && tree.HasLoss() {
		suppressLossInChecks(tree, checks)
	}
	if len(checks) == 0 {
		// Report parse loss if present; only report "no check
		// recognized in this file" for files the test runner itself collects.
		if tree.HasLoss() {
			return FileResult{
				Path:   path,
				Unread: &Unread{Path: path, Reason: fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())},
			}
		}
		if !reportNoCheck {
			return FileResult{Path: path}
		}
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: ReasonNoCheckRecognized},
		}
	}
	var unread *Unread
	if tree.HasLoss() {
		unread = &Unread{Path: path, Reason: fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())}
	}
	findings, unknown, cuts := evaluateChecksFull(plan, checks)
	if unknown > 0 || len(cuts) > 0 {
		unread = &Unread{
			Path:      path,
			Reason:    fmt.Sprintf("not judged: %d undecided check(s), %d evaluation limit(s)", unknown, len(cuts)),
			NotJudged: true,
		}
	}
	return FileResult{
		Path:     path,
		Checks:   checks,
		Findings: findings,
		Unread:   unread,
	}
}

// ScanFile reads and analyzes one file from disk.
func ScanFile(plan *query.Plan, path string, surface *language.Surface) (FileResult, error) {
	return ScanFileWithConfig(plan, path, surface, WebConfig{})
}

// ScanFileWithConfig reads and analyzes one file from disk with optional web runner config.
func ScanFileWithConfig(plan *query.Plan, path string, surface *language.Surface, webCfg WebConfig) (FileResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileResult{}, err
	}
	return ScanBytesWithConfig(plan, path, surface, data, webCfg), nil
}

// ScanPaths analyzes the given files one at a time and aggregates a Report.
func ScanPaths(plan *query.Plan, files []FileEntry) Report {
	return ScanPathsWithConfig(plan, files, WebConfig{})
}

// ScanPathsWithConfig analyzes the given files one at a time with optional web runner config.
func ScanPathsWithConfig(plan *query.Plan, files []FileEntry, webCfg WebConfig) Report {
	var rep Report
	for _, f := range files {
		rep.FilesScanned++
		fr, err := ScanFileWithConfig(plan, f.AbsPath, f.Surface, webCfg)
		if err != nil {
			rep.Unread = append(rep.Unread, Unread{Path: f.RelPath, Reason: fmt.Sprintf("read error: %v", err), NotJudged: true})
			continue
		}
		rep.ChecksRecognized += len(fr.Checks)
		for i := range fr.Findings {
			fr.Findings[i].Path = f.RelPath
			rep.Findings = append(rep.Findings, fr.Findings[i])
		}
		if fr.Unread != nil {
			u := *fr.Unread
			u.Path = f.RelPath
			rep.Unread = append(rep.Unread, u)
		}
	}
	return rep
}

// suppressLossInChecks clears finding flags for checks whose enclosing
// function (or module, when ModuleLoss is set) contains a syntax.Loss node.
// Checks stay in the slice so the file remains counted as read.
func suppressLossInChecks(tree *syntax.Tree, checks []Check) {
	if len(checks) == 0 {
		return
	}
	if tree.ModuleLoss().Valid() {
		for i := range checks {
			checks[i].Unread = true
		}
		return
	}
	var scopes []syntax.Span
	var collect func(syntax.Node)
	collect = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		if (n.Kind() == syntax.Function || n.Kind() == syntax.Lambda) && nodeHasLoss(n) {
			scopes = append(scopes, n.Span())
			return
		}
		for _, ch := range n.Children() {
			collect(ch)
		}
	}
	collect(tree.Root())
	for i := range checks {
		sp := checks[i].Span
		for _, s := range scopes {
			if sp.Start >= s.Start && sp.End <= s.End {
				checks[i].Unread = true
				break
			}
		}
	}
}

// FileEntry identifies one file to scan with its repo-relative path and surface.
type FileEntry struct {
	RelPath string
	AbsPath string
	Surface *language.Surface
}
