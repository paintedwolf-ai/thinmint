package core

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Options configures a one-file core scan.
type Options struct {
	Root         string
	Paths        []string
	Changed      string // base git revision for changed-file comparison
	Acknowledged string // path to YAML/JSON acknowledgements file
	Gate         bool
}

// RunResult is the complete scan output and process exit code.
type RunResult struct {
	Report   Report
	ExitCode int
}

var skipDirs = map[string]bool{
	".git":         true,
	".venv":        true,
	"venv":         true,
	"__pycache__":  true,
	"node_modules": true,
	"vendor":       true,
	"target":       true,
	"dist":         true,
	"build":        true,
}

// LoadAcks reads explicit YAML or JSON acknowledgements ({rule, path, text}).
func LoadAcks(path string) ([]Ack, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	root, err := docload.Decode(docload.Source{Name: path, Data: data})
	if err != nil {
		return nil, err
	}
	var doc struct {
		Acknowledged []Ack `doc:"acknowledged"`
	}
	if root.Object != nil {
		if err := docload.Into(root, &doc); err != nil {
			return nil, err
		}
		return doc.Acknowledged, nil
	}
	var list []Ack
	if err := docload.Into(root, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// Run executes a full or changed-file scan using the one-file core.
func Run(plan *query.Plan, opts Options) (RunResult, error) {
	root := opts.Root
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return RunResult{}, err
	}
	acks, err := LoadAcks(opts.Acknowledged)
	if err != nil {
		return RunResult{}, fmt.Errorf("load acknowledgements: %w", err)
	}

	if opts.Changed != "" {
		return runChanged(plan, absRoot, opts.Changed, acks, opts.Gate)
	}

	targets := opts.Paths
	if len(targets) == 0 {
		targets = []string{absRoot}
	}
	var files []FileEntry
	for _, t := range targets {
		absT := t
		if !filepath.IsAbs(absT) {
			absT = filepath.Join(absRoot, t)
		}
		info, err := os.Stat(absT)
		if err != nil {
			return RunResult{}, err
		}
		if !info.IsDir() {
			surf, ok := language.ForPath(absT)
			if !ok {
				continue
			}
			rel, _ := filepath.Rel(absRoot, absT)
			files = append(files, FileEntry{RelPath: filepath.ToSlash(rel), AbsPath: absT, Surface: surf})
			continue
		}
		err = filepath.WalkDir(absT, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if p != absT && skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			surf, ok := language.ForPath(p)
			if !ok || !isCandidateTestFile(p, surf) {
				return nil
			}
			rel, _ := filepath.Rel(absRoot, p)
			files = append(files, FileEntry{RelPath: filepath.ToSlash(rel), AbsPath: p, Surface: surf})
			return nil
		})
		if err != nil {
			return RunResult{}, err
		}
	}

	webCfg := detectWebConfig(absRoot)
	rep := ScanPathsWithConfig(plan, files, webCfg)
	if len(acks) > 0 {
		cmp := Compare(nil, rep.Findings, acks)
		rep.Findings = cmp.Findings
	}
	exitCode := 0
	if opts.Gate && hasNewOrUnclassified(rep.Findings) {
		exitCode = 1
	}
	return RunResult{Report: rep, ExitCode: exitCode}, nil
}

func runChanged(plan *query.Plan, repoRoot, baseRev string, acks []Ack, gate bool) (RunResult, error) {
	changedPaths, err := gitChangedFiles(repoRoot, baseRev)
	if err != nil {
		return RunResult{}, err
	}
	var baseFindings, headFindings []Finding
	var unread []Unread
	filesScanned := 0
	checksRecognized := 0
	hasUnreadable := false

	webCfg := detectWebConfig(repoRoot)
	for _, rel := range changedPaths {
		surf, ok := language.ForPath(rel)
		if !ok || !isCandidateTestFile(rel, surf) {
			continue
		}
		filesScanned++
		// Base side (missing file at base is fine: newly added test file).
		if baseBytes, exists, err := gitShowFile(repoRoot, baseRev, rel); err == nil && exists {
			bRes := ScanBytesWithConfig(plan, rel, surf, baseBytes, webCfg)
			baseFindings = append(baseFindings, bRes.Findings...)
		}
		// Head side (working tree; deleted file is fine).
		absPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
		headBytes, err := os.ReadFile(absPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			hasUnreadable = true
			unread = append(unread, Unread{Path: rel, Reason: fmt.Sprintf("read error: %v", err)})
			continue
		}
		hRes := ScanBytesWithConfig(plan, rel, surf, headBytes, webCfg)
		checksRecognized += len(hRes.Checks)
		headFindings = append(headFindings, hRes.Findings...)
		if hRes.Unread != nil {
			unread = append(unread, *hRes.Unread)
			if strings.HasPrefix(hRes.Unread.Reason, "parse error:") {
				hasUnreadable = true
			}
		}
	}

	cmp := Compare(baseFindings, headFindings, acks)
	rep := Report{
		Findings:         cmp.Findings,
		Unread:           unread,
		FilesScanned:     filesScanned,
		ChecksRecognized: checksRecognized,
	}
	exitCode := 0
	if hasUnreadable && gate {
		exitCode = 2
	} else if gate && cmp.NewCount > 0 {
		exitCode = 1
	}
	return RunResult{Report: rep, ExitCode: exitCode}, nil
}

func hasNewOrUnclassified(findings []Finding) bool {
	for _, f := range findings {
		if f.Status == "new" || f.Status == "" {
			return true
		}
	}
	return false
}

// isCandidateTestFile selects conventional test files for each surface.
func isCandidateTestFile(path string, surf *language.Surface) bool {
	base := strings.ToLower(filepath.Base(path))
	slash := strings.ToLower(filepath.ToSlash(path))
	switch surf.Name {
	case "py":
		if strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py") || base == "tests.py" {
			return true
		}
		return strings.Contains(slash, "/tests/") || strings.Contains(slash, "/test/")
	case "go":
		return strings.HasSuffix(base, "_test.go")
	case "js", "ts", "tsx":
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
			strings.Contains(slash, "/__tests__/") || strings.Contains(slash, "/tests/") || strings.Contains(slash, "/test/")
	case "rs":
		return strings.HasSuffix(base, ".rs") && (strings.Contains(slash, "/tests/") || strings.Contains(base, "test"))
	default:
		return false
	}
}

func gitChangedFiles(repoRoot, baseRev string) ([]string, error) {
	cmd := exec.Command("git", "-C", repoRoot, "diff", "--name-only", "-z", baseRev)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git diff %s: %w: %s", baseRev, err, strings.TrimSpace(stderr.String()))
	}
	if out.Len() == 0 {
		return nil, nil
	}
	parts := strings.Split(strings.TrimRight(out.String(), "\x00"), "\x00")
	var files []string
	for _, p := range parts {
		if p != "" {
			files = append(files, filepath.ToSlash(p))
		}
	}
	return files, nil
}

func gitShowFile(repoRoot, rev, relPath string) ([]byte, bool, error) {
	spec := rev + ":" + filepath.ToSlash(relPath)
	cmd := exec.Command("git", "-C", repoRoot, "show", spec)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if strings.Contains(msg, "does not exist") || strings.Contains(msg, "exists on disk, but not in") {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("git show %s: %w: %s", spec, err, strings.TrimSpace(msg))
	}
	return out.Bytes(), true, nil
}
