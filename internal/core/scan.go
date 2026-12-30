package core

import (
	"fmt"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// FileResult is the single-file analysis output, including recognized checks
// so tests and callers can prove a quiet file was actually read.
type FileResult struct {
	Path     string
	Checks   []Check
	Findings []Finding
	Unread   *Unread
	Notices  []Unread
}

// ScanBytes parses and analyzes a single test file in memory.
func ScanBytes(path string, surface *language.Surface, src []byte) FileResult {
	return ScanBytesWithConfig(path, surface, src, WebConfig{})
}

// ScanBytesWithConfig parses and analyzes a single test file with optional
// project-level JS/TS test runner configuration (for importless jest/vitest).
func ScanBytesWithConfig(path string, surface *language.Surface, src []byte, webCfg WebConfig) FileResult {
	return scanBytesInternal(path, surface, src, webCfg, nil, true, true)
}

func notJudgedParseResult(path string, err error) FileResult {
	return FileResult{
		Path:   path,
		Unread: &Unread{Path: path, Reason: fmt.Sprintf("not judged: parse error: %v", err), NotJudged: true},
	}
}

func scanBytesInternal(path string, surface *language.Surface, src []byte, webCfg WebConfig, disabled map[string]bool, suppressLoss, reportNoCheck bool) FileResult {
	tree, err := syntax.Parse(path, surface, src)
	if err != nil {
		return notJudgedParseResult(path, err)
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
		notices := applyAllowComments(tree, src, nil, nil, path, disabled, reportNoCheck)
		// Report parse loss if present; only report "no check
		// recognized in this file" for files the test runner itself collects.
		if tree.HasLoss() {
			return FileResult{
				Path:    path,
				Unread:  &Unread{Path: path, Reason: fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())},
				Notices: notices,
			}
		}
		if !reportNoCheck {
			return FileResult{Path: path, Notices: notices}
		}
		return FileResult{
			Path:    path,
			Unread:  &Unread{Path: path, Reason: ReasonNoCheckRecognized},
			Notices: notices,
		}
	}
	var unread *Unread
	if tree.HasLoss() {
		unread = &Unread{Path: path, Reason: fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())}
	}
	findings := evaluateChecksFiltered(checks, disabled)
	notices := applyAllowComments(tree, src, checks, findings, path, disabled, reportNoCheck)
	return FileResult{
		Path:     path,
		Checks:   checks,
		Findings: findings,
		Unread:   unread,
		Notices:  notices,
	}
}

// ScanFile reads and analyzes one file from disk.
func ScanFile(path string, surface *language.Surface) (FileResult, error) {
	return ScanFileWithConfig(path, surface, WebConfig{})
}

// ScanFileWithConfig reads and analyzes one file from disk with optional web runner config.
func ScanFileWithConfig(path string, surface *language.Surface, webCfg WebConfig) (FileResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileResult{}, err
	}
	return ScanBytesWithConfig(path, surface, data, webCfg), nil
}

// ScanPaths analyzes the given files one at a time and aggregates a Report.
func ScanPaths(files []FileEntry) Report {
	return ScanPathsWithConfig(files, WebConfig{})
}

// ScanPathsWithConfig analyzes the given files one at a time with optional web runner config.
func ScanPathsWithConfig(files []FileEntry, webCfg WebConfig) Report {
	var rep Report
	for _, f := range files {
		rep.FilesScanned++
		fr, err := ScanFileWithConfig(f.AbsPath, f.Surface, webCfg)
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
