package core

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Options configures a one-file core scan.
type Options struct {
	Root         string
	Paths        []string
	Changed      string // base git revision for changed-file comparison
	Acknowledged string // path to YAML/JSON acknowledgements file
	Gate         bool
	Workers      int      // 0 = automatic (min(6, GOMAXPROCS)), 1..6
	Excludes     []string // glob patterns relative to Root (supports **)
	Disabled     []string // rule IDs to disable
}

// RunResult is the complete scan output and process exit code.
type RunResult struct {
	Report   Report
	ExitCode int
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
	return decodeAcks(path, data)
}

func decodeAcks(name string, data []byte) ([]Ack, error) {
	root, err := docload.Decode(docload.Source{Name: name, Data: data})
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

// loadBaseAcks reads acknowledgements from the base commit tree so a PR cannot
// accept its own findings.
func loadBaseAcks(c checkout, baseCommit, ackPath string, baseTree map[string]treeEntry) ([]Ack, error) {
	if ackPath == "" {
		return nil, nil
	}
	rel, ok := c.relative(ackPath)
	if !ok {
		// Explicit file outside the repository has no base version.
		return LoadAcks(ackPath)
	}
	entry, exists := baseTree[rel]
	if !exists {
		// Absent at base: a PR cannot introduce a new ack file to accept its own findings.
		return nil, nil
	}
	if entry.err != nil {
		return nil, fmt.Errorf("base acknowledgements %s: %w", rel, entry.err)
	}
	var data []byte
	err := readBlobs(c.dir, 1, func(int) (string, int) { return entry.oid, entry.size }, func(_ int, b []byte) error {
		data = b
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("base acknowledgements %s: %w", rel, err)
	}
	return decodeAcks(rel, data)
}

func effectiveWorkers(n int) (int, error) {
	if n < 0 || n > 6 {
		return 0, fmt.Errorf("invalid worker count %d (expected 0 to 6)", n)
	}
	if n == 0 {
		return min(6, runtime.GOMAXPROCS(0)), nil
	}
	return n, nil
}

func validateOptions(opts Options) (map[string]bool, error) {
	for _, pat := range opts.Excludes {
		norm := pat
		if strings.HasSuffix(norm, "/") {
			norm = strings.TrimSuffix(norm, "/") + "/**"
		}
		if !supportedMochaPattern(norm) {
			return nil, fmt.Errorf("invalid exclude pattern %q", pat)
		}
	}
	var disabled map[string]bool
	if len(opts.Disabled) > 0 {
		disabled = make(map[string]bool, len(opts.Disabled))
		for _, id := range opts.Disabled {
			if !IsKnownRuleID(id) {
				return nil, fmt.Errorf("unknown rule ID %q in --disable", id)
			}
			disabled[id] = true
		}
	}
	return disabled, nil
}

func isExcludedByUser(relSlash string, excludes []string) bool {
	for _, pat := range excludes {
		if strings.HasSuffix(pat, "/") {
			if matchMochaPattern(strings.TrimSuffix(pat, "/")+"/**", relSlash) {
				return true
			}
			continue
		}
		if matchMochaPattern(pat, relSlash) {
			return true
		}
		if !strings.HasSuffix(pat, "/**") && matchMochaPattern(pat+"/**", relSlash) {
			return true
		}
	}
	return false
}

// Run executes a full or changed-file scan using the one-file core.
func Run(opts Options) (RunResult, error) {
	workers, err := effectiveWorkers(opts.Workers)
	if err != nil {
		return RunResult{}, err
	}
	disabled, err := validateOptions(opts)
	if err != nil {
		return RunResult{}, err
	}
	root := opts.Root
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return RunResult{}, err
	}
	if rr, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = rr
	}
	rootInfo, err := os.Stat(absRoot)
	if err != nil || !rootInfo.IsDir() {
		return RunResult{}, fmt.Errorf("--root must be a folder")
	}

	ackPath := opts.Acknowledged
	if ackPath != "" && !filepath.IsAbs(ackPath) {
		ackPath = filepath.Join(absRoot, ackPath)
	}
	if opts.Changed != "" {
		if len(opts.Paths) > 0 {
			return RunResult{}, fmt.Errorf("paths cannot be combined with --changed")
		}
		return runChanged(absRoot, opts.Changed, ackPath, opts.Gate, workers, opts.Excludes, disabled)
	}

	acks, err := LoadAcks(ackPath)
	if err != nil {
		return RunResult{}, fmt.Errorf("load acknowledgements: %w", err)
	}
	targets := opts.Paths
	if len(targets) == 0 {
		targets = []string{absRoot}
	}
	repoSettings := loadRepoSettings(absRoot)
	var files []FileEntry
	seenFiles := map[string]bool{}
	var preUnread []Unread
	hasUnreadable := false
	hasWebFile := false
	sawDir := false
	totalFound := 0
	var emptyDirs []string
	hasPyFile := false

	for _, t := range targets {
		absT := t
		if !filepath.IsAbs(absT) {
			absT = filepath.Join(absRoot, t)
		}
		info, err := os.Lstat(absT)
		if err != nil {
			hasUnreadable = true
			rel, _ := filepath.Rel(absRoot, absT)
			preUnread = append(preUnread, Unread{Path: filepath.ToSlash(rel), Reason: fmt.Sprintf("read error: %v", err), NotJudged: true})
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if resolved, rerr := filepath.EvalSymlinks(absT); rerr == nil {
				if st, serr := os.Stat(resolved); serr == nil && st.IsDir() {
					if rel, rerr := filepath.Rel(absRoot, resolved); rerr != nil || !filepath.IsLocal(rel) {
						hasUnreadable = true
						preUnread = append(preUnread, Unread{Path: filepath.ToSlash(t), Reason: "read error: outside root", NotJudged: true})
						continue
					}
					absT = resolved
					info = st
				}
			}
		}
		if !info.IsDir() {
			rel, err := filepath.Rel(absRoot, resolveParent(absT))
			if err != nil || !filepath.IsLocal(rel) {
				hasUnreadable = true
				preUnread = append(preUnread, Unread{Path: filepath.ToSlash(t), Reason: "read error: outside root", NotJudged: true})
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if isExcludedByUser(relSlash, opts.Excludes) {
				continue
			}
			surf, ok := language.ForPath(relSlash)
			if !ok {
				preUnread = append(preUnread, Unread{Path: relSlash, Reason: "unsupported file type"})
				continue
			}
			if isWebLang(surf.Name) {
				hasWebFile = true
			}
			if !seenFiles[relSlash] {
				seenFiles[relSlash] = true
				files = append(files, FileEntry{RelPath: relSlash, AbsPath: absT, Surface: surf})
			}
			totalFound++
			continue
		}
		sawDir = true
		dirFound := 0
		if resolved, rerr := filepath.EvalSymlinks(absT); rerr == nil {
			absT = resolved
		}
		err = filepath.WalkDir(absT, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, rerr := filepath.Rel(absRoot, p)
			if rerr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if d.IsDir() {
				if p != absT && excluded(relSlash) {
					return filepath.SkipDir
				}
				return nil
			}
			if excluded(relSlash) || isExcludedByUser(relSlash, opts.Excludes) {
				return nil
			}
			surf, ok := language.ForPath(relSlash)
			if !ok {
				return nil
			}
			if isWebLang(surf.Name) {
				hasWebFile = true
			}
			if surf.Name == "py" {
				hasPyFile = true
			}
			if !repoSettings.isCollectedByRunner(relSlash, surf) {
				return nil
			}
			dirFound++
			if !seenFiles[relSlash] {
				seenFiles[relSlash] = true
				files = append(files, FileEntry{RelPath: relSlash, AbsPath: p, Surface: surf})
			}
			return nil
		})
		if err != nil {
			return RunResult{}, err
		}
		if dirFound == 0 {
			dirLabel := "."
			if rel, rerr := filepath.Rel(absRoot, absT); rerr == nil && rel != "." && filepath.IsLocal(rel) {
				dirLabel = filepath.ToSlash(rel)
			}
			emptyDirs = append(emptyDirs, dirLabel)
		} else {
			totalFound += dirFound
		}
	}
	if sawDir && totalFound == 0 {
		hasNotJudged := false
		for _, u := range preUnread {
			if u.NotJudged {
				hasNotJudged = true
				break
			}
		}
		if !hasNotJudged {
			preUnread = append(preUnread, Unread{
				Path:      ".",
				Reason:    "not judged: no test files found",
				NotJudged: true,
			})
		}
		hasUnreadable = true
	} else {
		for _, dirLabel := range emptyDirs {
			preUnread = append(preUnread, Unread{
				Path:   dirLabel,
				Reason: "no test files found",
			})
		}
	}

	slices.SortFunc(files, func(a, b FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	webCfgCache := newWebConfigCache(absRoot)
	rep := scanFilesParallel(absRoot, files, webCfgCache, repoSettings, workers, disabled)
	if repoSettings.NoWebRunnerNotice != nil && hasWebFile {
		rep.Unread = append([]Unread{*repoSettings.NoWebRunnerNotice}, rep.Unread...)
	}
	if repoSettings.PytestNotice != nil && hasPyFile {
		rep.Unread = append([]Unread{*repoSettings.PytestNotice}, rep.Unread...)
	}
	if len(repoSettings.Notices) > 0 {
		rep.Unread = append(repoSettings.Notices, rep.Unread...)
	}
	if len(preUnread) > 0 {
		rep.Unread = append(preUnread, rep.Unread...)
	}
	for _, u := range rep.Unread {
		if u.NotJudged {
			hasUnreadable = true
		}
	}
	if len(acks) > 0 {
		cmp := Compare(nil, rep.Findings, acks)
		rep.Findings = cmp.Findings
	}
	exitCode := 0
	if opts.Gate && hasUnreadable {
		exitCode = 2
	} else if opts.Gate && hasNewOrUnclassified(rep.Findings) {
		exitCode = 1
	}
	return RunResult{Report: rep, ExitCode: exitCode}, nil
}

type webConfigCache struct {
	root  string
	mu    sync.Mutex
	byDir map[string]WebConfig
}

func newWebConfigCache(root string) *webConfigCache {
	return &webConfigCache{root: root, byDir: map[string]WebConfig{}}
}

func (c *webConfigCache) forFile(relPath string) WebConfig {
	dir := filepath.ToSlash(filepath.Dir(relPath))
	if dir == "" {
		dir = "."
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cfg, ok := c.byDir[dir]; ok {
		return cfg
	}
	cfg := detectWebConfigForFile(c.root, relPath)
	c.byDir[dir] = cfg
	return cfg
}

func scanFilesParallel(root string, files []FileEntry, webCfg *webConfigCache, rs RepoSettings, workers int, disabled map[string]bool) Report {
	results := make([]FileResult, len(files))
	readErrs := make([]error, len(files))
	if workers <= 1 || len(files) <= 1 {
		for i, f := range files {
			data, err := readRegularFile(root, f.RelPath)
			if err != nil {
				readErrs[i] = err
				continue
			}
			var cfg WebConfig
			if isWebLang(f.Surface.Name) {
				cfg = webCfg.forFile(f.RelPath)
			}
			results[i] = scanBytesInternal(f.RelPath, f.Surface, data, cfg, disabled, true, isRunnerCollectedTestFile(rs, f.RelPath, f.Surface))
		}
	} else {
		jobs := make(chan int, len(files))
		for i := range files {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		for range min(workers, len(files)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					f := files[i]
					data, err := readRegularFile(root, f.RelPath)
					if err != nil {
						readErrs[i] = err
						continue
					}
					var cfg WebConfig
					if isWebLang(f.Surface.Name) {
						cfg = webCfg.forFile(f.RelPath)
					}
					results[i] = scanBytesInternal(f.RelPath, f.Surface, data, cfg, disabled, true, isRunnerCollectedTestFile(rs, f.RelPath, f.Surface))
				}
			}()
		}
		wg.Wait()
	}

	var rep Report
	rep.FilesScanned = len(files)
	for i, f := range files {
		if readErrs[i] != nil {
			rep.Unread = append(rep.Unread, Unread{Path: f.RelPath, Reason: fmt.Sprintf("read error: %v", readErrs[i]), NotJudged: true})
			continue
		}
		fr := results[i]
		rep.ChecksRecognized += len(fr.Checks)
		rep.Findings = append(rep.Findings, fr.Findings...)
		if fr.Unread != nil {
			rep.Unread = append(rep.Unread, *fr.Unread)
		}
		rep.Unread = append(rep.Unread, fr.Notices...)
	}
	return rep
}

func runChanged(absRoot, baseRef, ackPath string, gate bool, workers int, excludes []string, disabled map[string]bool) (RunResult, error) {
	c, err := openCheckout(absRoot)
	if err != nil {
		return RunResult{}, err
	}
	prefix := ""
	if c.prefix != "" {
		if !filepath.IsLocal(filepath.FromSlash(c.prefix)) {
			return RunResult{}, fmt.Errorf("invalid Git prefix %q for --root", c.prefix)
		}
		prefix = c.prefix + "/"
	}
	baseCommit, err := commitRevision(c.dir, baseRef)
	if err != nil {
		return RunResult{}, err
	}
	rawBaseTree, err := lsTree(c.dir, baseCommit)
	if err != nil {
		return RunResult{}, err
	}
	acks, err := loadBaseAcks(c, baseCommit, ackPath, rawBaseTree)
	if err != nil {
		return RunResult{}, fmt.Errorf("load acknowledgements: %w", err)
	}
	sawBelowPrefix := false
	baseTree := make(map[string]treeEntry, len(rawBaseTree))
	for repoRel, ent := range rawBaseTree {
		if rel, ok := toRootRel(prefix, repoRel); ok {
			sawBelowPrefix = true
			baseTree[rel] = ent
		}
	}

	// List all tracked working-tree files with isolated Git (no diff/textconv/filters).
	list, err := runGitCmd(gitLsFiles, c.dir, "--stage", "--full-name", "-z", "--", ":/")
	if err != nil {
		return RunResult{}, err
	}
	seenPaths := map[string]bool{}
	var candidates []string
	for entry := range strings.SplitSeq(list, "\x00") {
		_, repoRel, ok := strings.Cut(entry, "\t")
		if !ok || repoRel == "" {
			continue
		}
		rel, ok := toRootRel(prefix, repoRel)
		if !ok || rel == "" {
			continue
		}
		sawBelowPrefix = true
		if excluded(rel) || seenPaths[rel] {
			continue
		}
		seenPaths[rel] = true
		candidates = append(candidates, rel)
	}
	// Include untracked, non-ignored files in the working tree.
	others, err := runGitCmd(gitLsFiles, c.dir, "--others", "--exclude-standard", "--full-name", "-z", "--", ":/")
	if err != nil {
		return RunResult{}, err
	}
	for repoRel := range strings.SplitSeq(others, "\x00") {
		if repoRel == "" {
			continue
		}
		rel, ok := toRootRel(prefix, repoRel)
		if !ok || rel == "" {
			continue
		}
		sawBelowPrefix = true
		if excluded(rel) || seenPaths[rel] {
			continue
		}
		seenPaths[rel] = true
		candidates = append(candidates, rel)
	}
	if prefix != "" && !sawBelowPrefix {
		return RunResult{}, fmt.Errorf("no files known to Git below --root")
	}
	for rel := range baseTree {
		if excluded(rel) || seenPaths[rel] {
			continue
		}
		candidates = append(candidates, rel)
	}
	slices.Sort(candidates)

	repoSettings := loadRepoSettings(absRoot)
	webCfgCache := newWebConfigCache(absRoot)
	var baseFindings, headFindings []Finding
	unread := slices.Clone(repoSettings.Notices)
	filesScanned := 0
	checksRecognized := 0
	hasUnreadable := false

	type changedItem struct {
		rel      string
		surf     *language.Surface
		hasBase  bool
		baseEnt  treeEntry
		headData []byte
		headOID  string
		headErr  error
	}
	var items []changedItem
	var fetchBase []int
	hasChangedWebFile := false
	hasChangedPyFile := false

	for _, rel := range candidates {
		if isExcludedByUser(rel, excludes) {
			continue
		}
		surf, ok := language.ForPath(rel)
		if !ok {
			continue
		}
		collected := repoSettings.isCollectedByRunner(rel, surf)
		wantWebNotice := repoSettings.NoWebRunnerNotice != nil && !hasChangedWebFile && isWebLang(surf.Name)
		wantPyNotice := repoSettings.PytestNotice != nil && !hasChangedPyFile && surf.Name == "py"
		if !collected && !wantWebNotice && !wantPyNotice {
			continue
		}
		baseEnt, hasBase := baseTree[rel]
		repoRel := prefix + rel
		headData, headErr := c.workingFile(repoRel)
		headOID := ""
		headMode := "100644"
		if headErr == nil {
			headOID = blobOID(c.objectFormat, headData)
		} else if !errors.Is(headErr, errMissing) {
			if oid, mode, oidErr := c.workingOID(repoRel); oidErr == nil {
				headOID, headMode = oid, mode
			}
		}
		// Gone at head with absent or unreadable base: nothing to judge (no exit 2 from an unreadable base).
		if errors.Is(headErr, errMissing) && (!hasBase || baseEnt.err != nil) {
			continue
		}
		// Unchanged blob OID and link/file mode: skip whether readable or not.
		if hasBase && headOID != "" && baseEnt.oid == headOID && (baseEnt.mode == "120000") == (headMode == "120000") {
			continue
		}
		if isWebLang(surf.Name) {
			hasChangedWebFile = true
		}
		if surf.Name == "py" {
			hasChangedPyFile = true
		}
		if !collected {
			continue
		}
		idx := len(items)
		items = append(items, changedItem{
			rel:      rel,
			surf:     surf,
			hasBase:  hasBase,
			baseEnt:  baseEnt,
			headData: headData,
			headOID:  headOID,
			headErr:  headErr,
		})
		if hasBase && baseEnt.err == nil {
			fetchBase = append(fetchBase, idx)
		}
	}

	baseBlobs := make([][]byte, len(items))
	if len(fetchBase) > 0 {
		err := readBlobs(c.dir, len(fetchBase), func(k int) (string, int) {
			it := items[fetchBase[k]]
			return it.baseEnt.oid, it.baseEnt.size
		}, func(k int, data []byte) error {
			baseBlobs[fetchBase[k]] = bytes.Clone(data)
			return nil
		})
		if err != nil {
			return RunResult{}, fmt.Errorf("read base blobs: %w", err)
		}
	}

	if repoSettings.NoWebRunnerNotice != nil && hasChangedWebFile {
		unread = append(unread, *repoSettings.NoWebRunnerNotice)
	}
	if repoSettings.PytestNotice != nil && hasChangedPyFile {
		unread = append(unread, *repoSettings.PytestNotice)
		hasUnreadable = true
	}
	_ = workers // single-file parsing for changed items is fast; full scans use parallel pool
	for i, it := range items {
		filesScanned++
		var cfg WebConfig
		if isWebLang(it.surf.Name) {
			cfg = webCfgCache.forFile(it.rel)
		}
		baseNotJudged := false
		if it.hasBase {
			if it.baseEnt.err != nil {
				hasUnreadable = true
				baseNotJudged = true
				unread = append(unread, Unread{Path: it.rel, Reason: fmt.Sprintf("read error (base): %v", it.baseEnt.err), NotJudged: true})
			} else {
				// On the base side, findings from functions with parse loss DO count
				// so an old finding does not look new once the syntax becomes readable.
				bRes := scanBytesInternal(it.rel, it.surf, baseBlobs[i], cfg, disabled, false, false)
				baseFindings = append(baseFindings, bRes.Findings...)
				if bRes.Unread != nil && bRes.Unread.NotJudged {
					baseNotJudged = true
					unread = append(unread, Unread{Path: it.rel, Reason: bRes.Unread.Reason + " (base)", NotJudged: true})
				} else if bRes.Unread != nil && strings.HasPrefix(bRes.Unread.Reason, "parse error:") {
					unread = append(unread, Unread{Path: it.rel, Reason: bRes.Unread.Reason + " (base)"})
				}
			}
		}
		if errors.Is(it.headErr, errMissing) {
			continue
		}
		if it.headErr != nil {
			hasUnreadable = true
			unread = append(unread, Unread{Path: it.rel, Reason: fmt.Sprintf("read error: %v", it.headErr), NotJudged: true})
			continue
		}
		hRes := scanBytesInternal(it.rel, it.surf, it.headData, cfg, disabled, true, isRunnerCollectedTestFile(repoSettings, it.rel, it.surf))
		checksRecognized += len(hRes.Checks)
		headFindings = append(headFindings, hRes.Findings...)
		if hRes.Unread != nil {
			unread = append(unread, *hRes.Unread)
			if hRes.Unread.NotJudged && !baseNotJudged {
				hasUnreadable = true
			}
		}
		unread = append(unread, hRes.Notices...)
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

// RepoPrefix returns the slash-separated path from the enclosing Git work tree
// root to root (with a trailing "/"), or "" when root is at the top or outside Git.
func RepoPrefix(root string) string {
	if root == "" {
		root = "."
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	c, err := openCheckout(absRoot)
	if err != nil || c.prefix == "" {
		return ""
	}
	return c.prefix + "/"
}

func toRootRel(prefix, repoRel string) (string, bool) {
	if prefix == "" {
		return repoRel, true
	}
	return strings.CutPrefix(repoRel, prefix)
}

// resolveParent resolves symlinks in abs's parent directory while keeping its
// final element intact so a symlinked file remains a symlink.
func resolveParent(abs string) string {
	abs = filepath.Clean(abs)
	if parent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(parent, filepath.Base(abs))
	}
	return abs
}

// isRunnerCollectedTestFile reports whether relSlash is explicitly named as a
// runner-collected test file (for "no check recognized" reporting).
// For Rust, only files under tests/ emit "no check recognized" when empty, since
// src/*.rs files are scanned for #[cfg(test)] / #[test] modules.
func isRunnerCollectedTestFile(rs RepoSettings, relSlash string, surf *language.Surface) bool {
	if surf == nil {
		return false
	}
	if surf.Name == "rs" {
		return strings.HasSuffix(relSlash, ".rs") && (strings.HasPrefix(relSlash, "tests/") || strings.Contains(relSlash, "/tests/"))
	}
	return rs.isCollectedByRunner(relSlash, surf)
}
