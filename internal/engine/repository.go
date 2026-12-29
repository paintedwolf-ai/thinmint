package engine

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type snapshot struct {
	root      checkout
	files     map[string]string
	oids      map[string]string // readable working files, for base reuse and HEAD comparison
	selected  map[string]bool
	bad       map[string]bool
	unread    map[string]string        // the warning for each file that was not read
	indexOIDs map[string]string        // indexed blob OIDs for unread working-tree files
	parsing   map[string]parseCoverage // needed only if the selected revision contains syntax loss
	tracked   map[string]bool
	digest    string
	warnings  []string
	index     *index.Index
	code      map[string]index.Code
	read      func(string, graphlower.Consumer) ([]*graph.Test, error)
	failed    func() map[string]error
	support   int
	workers   int
	named     *selection
}

func (s *snapshot) sourceLoss(path string) bool {
	return s.bad[path] || s.index != nil && s.index.Losses(path) > 0
}

// Staleness claims absence across the whole repository. A recovered
// declaration says nothing about siblings that parsing might have lost.
func (s *snapshot) completeCoverage(run *Run) bool {
	if run.Unresolved != 0 || run.Truncated != 0 || len(run.Errors) != 0 || len(run.UnanalyzedPaths) != 0 {
		return false
	}
	// Nonregular entries can be missing from files entirely.
	if len(s.bad) != 0 {
		return false
	}
	for path := range s.files {
		c := s.code[path]
		if !c.Known || c.Tests && !s.selected[path] || s.sourceLoss(path) {
			return false
		}
	}
	return true
}

func oidHexLen(format string) int {
	if format == "sha256" {
		return 64
	}
	return 40
}

func blobOID(format string, b []byte) string {
	var h hash.Hash
	if format == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// gitLocalEnvVars lists the Git repository-selection variables reported by
// `git rev-parse --local-env-vars` that override Cmd.Dir when inherited.
var gitLocalEnvVars = map[string]bool{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_COMMON_DIR":                   true,
	"GIT_CONFIG":                       true,
	"GIT_CONFIG_COUNT":                 true,
	"GIT_CONFIG_PARAMETERS":            true,
	"GIT_DIR":                          true,
	"GIT_GRAFT_FILE":                   true,
	"GIT_IMPLICIT_WORK_TREE":           true,
	"GIT_INDEX_FILE":                   true,
	"GIT_NO_REPLACE_OBJECTS":           true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_PREFIX":                       true,
	"GIT_REPLACE_REF_BASE":             true,
	"GIT_SHALLOW_FILE":                 true,
	"GIT_WORK_TREE":                    true,
}

func gitCommand(subcmd, dir string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", subcmd}, args...)
	c := exec.Command("git", full...)
	env := os.Environ()
	if dir != "" {
		c.Dir = dir
		filtered := make([]string, 0, len(env)+4)
		for _, entry := range env {
			key, _, _ := strings.Cut(entry, "=")
			if gitLocalEnvVars[key] {
				continue
			}
			filtered = append(filtered, entry)
		}
		env = filtered
	}
	c.Env = append(env, "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_LITERAL_PATHSPECS=0")
	return c
}

func git(subcmd, dir string, args ...string) (string, error) {
	cmd := gitCommand(subcmd, dir, args...)
	var out string
	var e error
	if subcmd == "ls-tree" || subcmd == "ls-files" {
		limits := listingLimits{entries: 250_000, bytes: 32 << 20, record: 64 << 10}
		out, e = limits.output(cmd)
	} else {
		var b []byte
		b, e = cmd.Output()
		out = string(b)
	}
	if e != nil {
		var exit *exec.ExitError
		if errors.As(e, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("git %s failed: %w: %s", subcmd, e, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s failed: %w", subcmd, e)
	}
	return out, nil
}

// commitRevision resolves ref to a commit. Trees, blobs and unknown names are
// refused.
func commitRevision(dir, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	out, err := git("rev-parse", dir, "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%q does not name a commit", ref)
	}
	return strings.TrimSpace(out), nil
}

func excluded(path string) bool {
	for _, part := range strings.Split(path, "/") {
		switch part {
		case ".git", "third_party", "vendor", "node_modules", "testdata", "target", ".venv":
			return true
		}
	}
	return false
}

const fileLimit = 4 << 20

var errMissing = errors.New("missing from the work tree")

// workingFile reads a repository-relative path without following links.
func (c checkout) workingFile(rel string) ([]byte, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return nil, fmt.Errorf("outside root")
	}
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		info, e := os.Lstat(c.file(d))
		if errors.Is(e, os.ErrNotExist) {
			return nil, errMissing
		}
		if e != nil || !info.IsDir() {
			return nil, fmt.Errorf("unsafe parent")
		}
	}
	name := c.file(rel)
	info, e := os.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, errMissing
	}
	if e != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("nonregular")
	}
	if info.Size() > fileLimit {
		return nil, fmt.Errorf("larger than 4 MiB")
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(info, st) {
		return nil, fmt.Errorf("file changed during open")
	}
	b, e := io.ReadAll(io.LimitReader(f, fileLimit+1))
	if e != nil {
		return nil, e
	}
	end, e := os.Lstat(name)
	if e != nil || !os.SameFile(info, end) || !info.ModTime().Equal(end.ModTime()) || int64(len(b)) != info.Size() {
		return nil, fmt.Errorf("file changed during scan")
	}
	return b, nil
}

// snapshotOf reads the committed blobs of rev, or the index and working tree
// when rev is empty. A committed snapshot never reads the index or the
// working tree, so local edits and unmerged entries cannot affect it. Paths
// are repository-relative and select from the working tree only.
func snapshotOf(dir, rev string, paths []string, workers int, conventions *frameworks.Set, reuse *snapshot, storage *syntax.Storage) (*snapshot, error) {
	if workers < 0 || workers > 6 {
		return nil, fmt.Errorf("invalid worker count %d (expected 0 to 6)", workers)
	}
	s := &snapshot{files: map[string]string{}, bad: map[string]bool{}, unread: map[string]string{}}
	root, err := openCheckout(dir)
	if err != nil {
		return nil, err
	}
	s.root = root
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	var list string
	if rev != "" {
		list, err = git("ls-tree", s.root.dir, "-rlz", "--full-tree", rev)
	} else {
		s.oids = map[string]string{}
		s.selected = map[string]bool{}
		s.named = newSelection(paths, conventions, storage)
		list, err = git("ls-files", s.root.dir, "--stage", "--full-name", "-z", "--", ":/")
	}
	if err != nil {
		return nil, err
	}
	type file struct {
		path, oid     string
		size          int
		hash, warning string
	}
	var inputs []file
	tracked := map[string]bool{}
	s.tracked = tracked
	h := sha256.New()
	for entry := range strings.SplitSeq(list, "\x00") {
		header, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		cols := strings.Fields(header)
		if rev == "" && len(cols) >= 3 {
			s.named.track(path, cols[0], cols[1])
		}
		if excluded(path) {
			continue
		}
		if len(cols) < 3 || !strings.HasPrefix(cols[0], "100") {
			s.bad[path] = true
			s.warnings = append(s.warnings, display.Path(path)+": nonregular entry")
			if index.Reads(path, conventions) {
				tracked[path] = true // others follow a link, so what it says is not known
			}
			continue
		}
		if rev == "" && cols[2] != "0" {
			return nil, fmt.Errorf("unmerged index entry %q", path)
		}
		tracked[path] = true
		fmt.Fprintf(h, "%d:%s", len(path), path)
		if !index.Reads(path, conventions) {
			continue
		}
		it := file{path: path}
		if rev == "" {
			_, source := language.ForPath(path)
			if s.named.covering(path, func(c *coverage) { c.source = c.source || source }) {
				s.selected[path] = true
			}
			it.oid = cols[1]
		} else {
			it.oid = cols[2]
			it.size, err = strconv.Atoi(cols[3])
			if err != nil || it.size > fileLimit {
				it.warning = "larger than 4 MiB"
				if err != nil {
					it.warning = "invalid size"
				}
			}
		}
		inputs = append(inputs, it)
	}
	if rev == "" {
		if err := s.named.missing(root); err != nil {
			return nil, err
		}
		warning, err := untrackedSource(s.root.dir, conventions)
		if err != nil {
			return nil, err
		}
		if warning != "" {
			s.warnings = append(s.warnings, warning)
		}
	}
	files := index.NewWithStorage(tracked, conventions, storage)
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	type job struct {
		i int
		b []byte
	}
	jobs := make(chan job)
	stopped := make(chan struct{})
	// Stop submitting jobs on the first refusal. After joining, report the
	// earliest refused file in input order, independent of worker order.
	var first int
	var refusal error
	var mu sync.Mutex
	refuse := func(i int, e error) {
		mu.Lock()
		defer mu.Unlock()
		if refusal == nil {
			close(stopped)
		}
		if refusal == nil || i < first {
			first, refusal = i, e
		}
	}
	stoppedBy := func() error {
		mu.Lock()
		defer mu.Unlock()
		return refusal
	}
	send := func(j job) error {
		select {
		case <-stopped:
			return stoppedBy()
		default:
		}
		select {
		case <-stopped:
			return stoppedBy()
		case jobs <- j:
			return nil
		}
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				f := &inputs[j.i]
				var e error
				if rev == "" {
					j.b, e = s.root.workingFile(f.path)
					if e == nil {
						f.oid = blobOID(s.root.objectFormat, j.b)
					}
				}
				if e == nil {
					f.hash = fmt.Sprintf("%x", sha256.Sum256(j.b))
					if reuse == nil || reuse.files[f.path] != f.hash || !files.Reuse(reuse.index, f.path) {
						e = files.Add(f.path, j.b)
					}
				}
				if syntax.Refused(e) {
					refuse(j.i, e)
					return
				}
				if e != nil {
					if pe, ok := e.(*os.PathError); ok {
						e = pe.Err
					}
					f.warning = e.Error()
				}
			}
		}()
	}
	if rev == "" {
		for i := range inputs {
			if err = send(job{i: i}); err != nil {
				break
			}
		}
	} else {
		// Oversized blobs are never read. They stay in the source digest with
		// an empty hash, exactly as an oversized working file does.
		var fetch []int
		for i := range inputs {
			f := &inputs[i]
			if f.warning != "" {
				continue
			}
			if reuse != nil && len(f.oid) == oidHexLen(s.root.objectFormat) && reuse.oids[f.path] == f.oid && files.Reuse(reuse.index, f.path) {
				f.hash = reuse.files[f.path]
				continue
			}
			fetch = append(fetch, i)
		}
		if len(fetch) > 0 {
			err = blobs(s.root.dir, len(fetch), func(k int) (string, int) { return inputs[fetch[k]].oid, inputs[fetch[k]].size }, func(k int, b []byte) error { return send(job{fetch[k], b}) })
		}
	}
	close(jobs)
	wg.Wait()
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, err
	}
	for _, f := range inputs {
		if f.warning != "" {
			s.bad[f.path] = true
			s.warnings = append(s.warnings, display.Path(f.path)+": "+f.warning)
			s.unread[f.path] = f.warning
			if rev == "" && f.oid != "" {
				if s.indexOIDs == nil {
					s.indexOIDs = map[string]string{}
				}
				s.indexOIDs[f.path] = f.oid
			}
		} else if s.oids != nil && f.oid != "" {
			s.oids[f.path] = f.oid
		}
		s.files[f.path] = f.hash
		fmt.Fprintf(h, "%d:%s%s", len(f.path), f.path, f.hash)
	}
	s.digest = fmt.Sprintf("%x", h.Sum(nil))
	s.index, s.workers = files, workers
	return s, nil
}

// untrackedSource says how many files the scan would read if Git tracked them.
// What they define or change is not seen.
func untrackedSource(dir string, set *frameworks.Set) (string, error) {
	list, err := git("ls-files", dir, "--others", "--exclude-standard", "--full-name", "-z", "--", ":/")
	if err != nil {
		return "", err
	}
	var found []string
	for file := range strings.SplitSeq(list, "\x00") {
		if file != "" && !excluded(file) && index.Reads(file, set) {
			found = append(found, display.Path(file))
		}
	}
	switch len(found) {
	case 0:
		return "", nil
	case 1:
		return found[0] + ": not tracked by Git, so it was not read", nil
	case 2:
		return found[0] + " and " + found[1] + ": not tracked by Git, so they were not read", nil
	}
	return fmt.Sprintf("%s, %s and %d more files: not tracked by Git, so they were not read", found[0], found[1], len(found)-2), nil
}

type treeEntry struct {
	oid  string
	size int
}

// baseTreeOIDs reads only the tree metadata for base (no blobs, no parsing).
func baseTreeOIDs(dir, base string, set *frameworks.Set) (entries map[string]treeEntry, bad map[string]bool, err error) {
	list, err := git("ls-tree", dir, "-rlz", "--full-tree", base)
	if err != nil {
		return nil, nil, err
	}
	entries = map[string]treeEntry{}
	bad = map[string]bool{}
	for entry := range strings.SplitSeq(list, "\x00") {
		header, path, ok := strings.Cut(entry, "\t")
		if !ok || excluded(path) {
			continue
		}
		cols := strings.Fields(header)
		if len(cols) < 3 || !strings.HasPrefix(cols[0], "100") {
			bad[path] = true
			continue
		}
		if !index.Reads(path, set) {
			continue
		}
		size, e := strconv.Atoi(cols[3])
		if e != nil || size > fileLimit {
			bad[path] = true
			continue
		}
		entries[path] = treeEntry{oid: cols[2], size: size}
	}
	return entries, bad, nil
}

func (s *snapshot) lower(path string) ([]*graph.Test, error) { return s.read(path, nil) }

// discover resolves the files and finds which of them hold tests. That can depend
// on every file, so it waits until all are read. A comparison needs both
// complete inventories even when only a copy is selected.
func (s *snapshot) discover(open *index.Revision, limit uint64, compare bool) {
	s.read = func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
		return open.Read(path, limit, consume)
	}
	s.failed = open.Failed
	for _, path := range open.UnreadSettings() {
		s.bad[path] = true
		s.warnings = append(s.warnings, display.Path(path)+": the settings of the test runner could not be parsed")
	}
	paths := slices.Sorted(maps.Keys(s.files))
	found := make([]index.Code, len(paths))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range s.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < len(paths); i = int(next.Add(1)) - 1 {
				if _, source := language.ForPath(paths[i]); source {
					found[i] = open.Code(paths[i], compare || s.selected[paths[i]])
				} else {
					found[i] = index.Code{Known: true}
				}
			}
		}()
	}
	wg.Wait()
	for path := range open.Failed() {
		s.bad[path] = true
	}
	s.code = map[string]index.Code{}
	for i, path := range paths {
		c := found[i]
		if warning := s.unread[path]; warning != "" && !c.Known {
			c.Why = warning
		}
		s.code[path] = c
		n := s.index.Losses(path)
		if s.named != nil {
			if !c.Tests {
				s.support++
			}
			s.named.read(path, c, s.unread[path] == "")
			if n > 0 && s.parsing == nil {
				s.parsing = make(map[string]parseCoverage)
			}
		}
		if n > 0 && (c.Tests || !c.Known) {
			s.warnings = append(s.warnings, fmt.Sprintf("%s: %d places could not be parsed", display.Path(path), n))
		}
	}
	slices.Sort(s.warnings)
}

func (s *snapshot) sameFile(old *snapshot, from, path string) bool {
	return old != nil && s.files[path] != "" && old.files[from] == s.files[path] && old.bad[from] == s.bad[path]
}

// Previously excluded source can enter runner selection without a byte edit.
func (s *snapshot) sameCoverage(old *snapshot, from, path string) bool {
	return s.sameFile(old, from, path) && (!old.code[from].Excluded || s.code[path].Excluded)
}

// mayHoldTests lists remaining selected files whose test status or
// completeness is uncertain. With an older revision it lists those
// whose bytes changed or whose discovery lost its classification or gained
// unsettled declarations.
func (s *snapshot) mayHoldTests(old *snapshot, seen map[string]bool, moves fileMoves) ([]Unanalyzed, error) {
	var out []Unanalyzed
	routes := openRoutes{registrationFile: registrationFile{source: s, other: old, moves: moves}}
	for _, path := range slices.Sorted(maps.Keys(s.code)) {
		c := s.code[path]
		// A named gap may already have required parsing its indexed source.
		if !c.Known && s.selected[path] && !seen[path] {
			from := moves.at(path).from
			if s.unread[path] != "" {
				// A matching digest alone cannot establish registration at a new path.
				from = path
				if _, isSource := language.ForPath(path); !isSource {
					continue
				}
				// Working files already read and refused during snapshotOf have a hash;
				// reuse their recorded reason instead of parsing them a second time.
				if s.files[path] == "" {
					possible, err := s.named.mayHoldTestsInBlob(s.root, path, s.indexOIDs[path])
					if err != nil {
						return nil, err
					}
					if !possible {
						continue
					}
				}
			}
			why := ""
			if !s.sameCoverage(old, from, path) {
				why = c.Why
			} else if !s.sameInputs(old) {
				before := old.code[from]
				why = routes.newRoute(before, c)
				// An old unresolved site neither explains nor hides loss of
				// the file's classification. A runner exclusion can explain it.
				if why == "" && before.Tests && !c.Tests && !before.LostFileMatch(c) && s.index.Losses(path) > 0 {
					why = "it contained tests in the base and is now unclassified with incomplete syntax"
				}
			}
			if why != "" {
				why = stripPathPrefix(path, why)
				prefix := "may hold tests, "
				if c.Tests {
					prefix = "may hold more tests, "
				}
				out = append(out, Unanalyzed{Path: path, Reason: prefix + why})
			}
		}
	}
	return out, nil
}

// blob reads one object that is small enough to analyze.
func blob(dir, oid string) ([]byte, error) {
	text, err := git("cat-file", dir, "-s", oid)
	if err != nil {
		return nil, err
	}
	size, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || size > fileLimit {
		return nil, fmt.Errorf("object %s cannot be read", oid)
	}
	var out []byte
	err = blobs(dir, 1, func(int) (string, int) { return oid, size }, func(_ int, b []byte) error { out = b; return nil })
	return out, err
}

// Read raw blobs by immutable object IDs. No Git filters, hooks or checkout.
func blobs(dir string, count int, source func(int) (string, int), emit func(int, []byte) error) error {
	cmd := gitCommand("cat-file", dir, "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReader(out)
	for i := range count {
		oid, size := source(i)
		if _, err = fmt.Fprintln(in, oid); err != nil {
			break
		}
		var line string
		line, err = r.ReadString('\n')
		if err != nil || line != fmt.Sprintf("%s blob %d\n", oid, size) {
			err = fmt.Errorf("invalid object %s", oid)
			break
		}
		b := make([]byte, size+1)
		if _, err = io.ReadFull(r, b); err != nil {
			break
		}
		if err = emit(i, b[:size]); err != nil {
			break
		}
	}
	in.Close()
	out.Close()
	wait := cmd.Wait()
	if err != nil {
		return err
	}
	return wait
}
