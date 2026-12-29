package core

import (
	"fmt"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// FileResult is the single-file analysis output, including recognized checks
// so tests and callers can prove a quiet file was actually read (580).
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
	tree, err := syntax.Parse(path, surface, src)
	if err != nil {
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: fmt.Sprintf("parse error: %v", err)},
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
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: ReasonNoCheckRecognized},
		}
	}
	if len(checks) == 0 {
		// If the file could not be parsed cleanly and had no recognized checks,
		// report the parse loss; otherwise report "no check recognized in this file" (581).
		reason := ReasonNoCheckRecognized
		if tree.HasLoss() {
			reason = fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())
		}
		return FileResult{
			Path:   path,
			Unread: &Unread{Path: path, Reason: reason},
		}
	}
	var unread *Unread
	if tree.HasLoss() {
		unread = &Unread{Path: path, Reason: fmt.Sprintf("parse error: %d unreadable syntax region(s)", tree.LossCount())}
	}
	findings := EvaluateChecks(plan, checks)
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
			rep.Unread = append(rep.Unread, Unread{Path: f.RelPath, Reason: fmt.Sprintf("read error: %v", err)})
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

// FileEntry identifies one file to scan with its repo-relative path and surface.
type FileEntry struct {
	RelPath string
	AbsPath string
	Surface *language.Surface
}
