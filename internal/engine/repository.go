package engine

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type snapshot struct {
	files    map[string]string
	oids     map[string]string
	selected map[string]bool
	bad      map[string]bool
	tracked  map[string]bool
	digest   string
	warnings []string
	index    *graph.Index
	lower    func(string) []*graph.Test
	support  int
	// parsed tracks which paths have been indexed when demand-loading.
	parsed map[string]bool
}

func (s *snapshot) allTestsSelected() bool {
	if s == nil {
		return false
	}
	for p := range s.files {
		if graph.TestFile(p) && !s.selected[p] {
			return false
		}
	}
	return true
}

func blobOID(b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func gitCommand(subcmd string, args ...string) *exec.Cmd {
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", subcmd}, args...)
	c := exec.Command("git", full...)
	c.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	return c
}
func git(subcmd string, args ...string) (string, error) {
	b, e := gitCommand(subcmd, args...).Output()
	if e != nil {
		return "", fmt.Errorf("git %s failed: %w", subcmd, e)
	}
	return string(b), nil
}

// commitRevision resolves ref to a commit. Trees, blobs and unknown names are
// refused.
func commitRevision(ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	out, err := git("rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%q does not name a commit", ref)
	}
	return strings.TrimSpace(out), nil
}

// BaseFileStatus classifies the result of looking up a path at a base revision.
type BaseFileStatus int

const (
	BaseFilePresent BaseFileStatus = iota
	BaseFileAbsent
	BaseFileExternal
	BaseFileMissingHistory
)

func repoRelativePath(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	rootOut, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}
	root := strings.TrimSpace(rootOut)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	abs := path
	if !filepath.IsAbs(abs) {
		wd, err := os.Getwd()
		if err != nil {
			return "", false
		}
		abs = filepath.Join(wd, path)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	} else if dirResolved, derr := filepath.EvalSymlinks(filepath.Dir(abs)); derr == nil {
		abs = filepath.Join(dirResolved, filepath.Base(abs))
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	return rel, true
}

// ReadBaseRevisionFile resolves path against the checkout root and reads the
// corresponding tracked file at rev. Absolute paths inside the checkout are
// normalized to repository-relative paths; paths outside the checkout return
// BaseFileExternal; invalid revisions or git failures return
// BaseFileMissingHistory so missing history is never conflated with a known
// absent file (BaseFileAbsent).
func ReadBaseRevisionFile(rev, path string) ([]byte, BaseFileStatus) {
	if rev == "" || path == "" {
		return nil, BaseFileMissingHistory
	}
	rel, ok := repoRelativePath(path)
	if !ok {
		return nil, BaseFileExternal
	}
	commit, err := commitRevision(rev)
	if err != nil {
		return nil, BaseFileMissingHistory
	}
	entry, err := git("ls-tree", "-z", commit, "--", rel)
	if err != nil {
		return nil, BaseFileMissingHistory
	}
	if strings.TrimSpace(entry) == "" {
		return nil, BaseFileAbsent
	}
	out, err := git("cat-file", "-p", commit+":"+rel)
	if err != nil {
		return nil, BaseFileMissingHistory
	}
	return []byte(out), BaseFilePresent
}

// ReadRevisionFile reads a tracked file at rev using read-only git cat-file.
// Returns (nil, false) when the path does not exist at rev or rev is invalid.
func ReadRevisionFile(rev, relPath string) ([]byte, bool) {
	data, status := ReadBaseRevisionFile(rev, relPath)
	return data, status == BaseFilePresent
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

func workingFile(path string) ([]byte, error) {
	if !filepath.IsLocal(path) {
		return nil, fmt.Errorf("outside root")
	}
	for d := filepath.Dir(path); d != "."; d = filepath.Dir(d) {
		info, e := os.Lstat(d)
		if e != nil || !info.IsDir() {
			return nil, fmt.Errorf("unsafe parent")
		}
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("missing or nonregular")
	}
	if info.Size() > fileLimit {
		return nil, fmt.Errorf("larger than 4 MiB")
	}
	f, e := os.Open(path)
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
	end, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, end) || !info.ModTime().Equal(end.ModTime()) || int64(len(b)) != info.Size() {
		return nil, fmt.Errorf("file changed during scan")
	}
	return b, nil
}

// snapshotOf reads the committed blobs of rev, or the index and working tree
// when rev is empty. A committed snapshot never reads the index or the
// working tree, so local edits and unmerged entries cannot affect it.
func snapshotOf(rev string, paths []string, workers int, conventions *frameworks.Set, reuse *snapshot) (*snapshot, error) {
	return buildSnapshot(rev, paths, workers, conventions, reuse, nil)
}

func buildSnapshot(rev string, paths []string, workers int, conventions *frameworks.Set, reuse *snapshot, demand map[string]bool) (*snapshot, error) {
	s := &snapshot{files: map[string]string{}, oids: map[string]string{}, selected: map[string]bool{}, bad: map[string]bool{}}
	var list string
	var err error
	if rev != "" {
		list, err = git("ls-tree", "-rlz", rev, "--", ".")
	} else {
		list, err = git("ls-files", "--stage", "-z")
	}
	if err != nil {
		return nil, err
	}
	if len(paths) > 0 {
		var selected string
		var e error
		if rev != "" {
			selected, e = git("ls-tree", append([]string{"-r", "--name-only", "-z", rev, "--"}, paths...)...)
		} else {
			selected, e = git("ls-files", append([]string{"-z", "--"}, paths...)...)
		}
		if e != nil {
			return nil, fmt.Errorf("invalid path selection: %w", e)
		}
		for _, p := range paths {
			if rev != "" {
				entry, lerr := git("ls-tree", "-z", rev, "--", p)
				if lerr != nil || strings.TrimSpace(entry) == "" {
					return nil, fmt.Errorf("path %q not found at %s", p, rev)
				}
			} else {
				if _, serr := os.Lstat(p); serr != nil {
					matched, lerr := git("ls-files", "-z", "--", p)
					if lerr != nil || strings.TrimSpace(matched) == "" {
						return nil, fmt.Errorf("path %q not found", p)
					}
				}
			}
		}
		for _, p := range strings.Split(selected, "\x00") {
			if p != "" {
				s.selected[p] = true
			}
		}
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
	for _, entry := range strings.Split(list, "\x00") {
		header, path, ok := strings.Cut(entry, "\t")
		if !ok || excluded(path) {
			continue
		}
		cols := strings.Fields(header)
		if len(cols) < 3 || !strings.HasPrefix(cols[0], "100") {
			s.bad[path] = true
			s.warnings = append(s.warnings, path+": nonregular entry")
			continue
		}
		if rev == "" && cols[2] != "0" {
			return nil, fmt.Errorf("unmerged index entry %q", path)
		}
		tracked[path] = true
		if strings.HasSuffix(path, ".snap") {
			if rev != "" {
				s.oids[path] = cols[2]
			} else if data, rerr := workingFile(path); rerr == nil {
				s.oids[path] = blobOID(data)
			}
		}
		fmt.Fprintf(h, "%d:%s", len(path), path)
		if graph.Language(path) == "" && filepath.Base(path) != "go.mod" && filepath.Base(path) != "Cargo.toml" {
			continue
		}
		if len(paths) == 0 {
			s.selected[path] = true
		}
		it := file{path: path}
		if rev != "" {
			it.oid = cols[2]
			it.size, err = strconv.Atoi(cols[3])
			if err != nil || it.size > fileLimit {
				it.warning = path + ": larger than 4 MiB"
				if err != nil {
					it.warning = path + ": invalid size"
				}
			}
		}
		if !graph.TestFile(path) {
			s.support++
		}
		inputs = append(inputs, it)
	}
	index := &graph.Index{Frameworks: conventions}
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	if demand != nil {
		s.parsed = map[string]bool{}
	}
	type job struct {
		i int
		b []byte
	}
	byPath := map[string]int{}
	for i := range inputs {
		byPath[inputs[i].path] = i
	}
	jobs := make(chan job)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				f := &inputs[j.i]
				var e error
				if rev == "" {
					j.b, e = workingFile(f.path)
					if e == nil {
						f.oid = blobOID(j.b)
					}
				}
				if e == nil {
					f.hash = fmt.Sprintf("%x", sha256.Sum256(j.b))
					if demand == nil || demand[f.path] {
						if reuse == nil || reuse.files[f.path] != f.hash || !index.Reuse(reuse.index, f.path) {
							e = index.Add(f.path, j.b)
						}
					}
				}
				if e != nil {
					f.warning = f.path + ": " + e.Error()
				}
			}
		}()
	}
	if rev == "" {
		for i := range inputs {
			jobs <- job{i: i}
		}
	} else {
		hashByOID := map[string]string{}
		if reuse != nil {
			for p, oid := range reuse.oids {
				if oid != "" && reuse.files[p] != "" {
					hashByOID[oid] = reuse.files[p]
				}
			}
		}
		// Oversized blobs are never read. They stay in the source digest with
		// an empty hash, exactly as an oversized working file does.
		var fetch []int
		for i := range inputs {
			f := &inputs[i]
			if f.warning != "" {
				continue
			}
			if reuse != nil && len(f.oid) == 40 {
				if reuse.oids[f.path] == f.oid {
					f.hash = reuse.files[f.path]
					if demand == nil || demand[f.path] {
						if index.Reuse(reuse.index, f.path) {
							continue
						}
					} else {
						continue
					}
				} else if demand != nil && !demand[f.path] {
					if h, ok := hashByOID[f.oid]; ok {
						f.hash = h
					} else {
						f.hash = "oid:" + f.oid
					}
					continue
				}
			}
			fetch = append(fetch, i)
		}
		if len(fetch) > 0 {
			err = blobs(len(fetch), func(k int) (string, int) { return inputs[fetch[k]].oid, inputs[fetch[k]].size }, func(k int, b []byte) { jobs <- job{fetch[k], b} })
		}
	}
	close(jobs)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	for _, f := range inputs {
		if f.warning != "" {
			s.bad[f.path] = true
			s.warnings = append(s.warnings, f.warning)
		}
		s.files[f.path] = f.hash
		if f.oid != "" && f.warning == "" {
			s.oids[f.path] = f.oid
		}
		fmt.Fprintf(h, "%d:%s%s", len(f.path), f.path, f.hash)
	}
	s.digest = fmt.Sprintf("%x", h.Sum(nil))
	s.index = index
	if demand != nil && len(demand) > 0 {
		var queue []string
		for p := range demand {
			if i, ok := byPath[p]; ok && inputs[i].warning == "" {
				s.parsed[p] = true
				queue = append(queue, p)
			}
		}
		// Transitively parse only dependencies of demanded files.
		for len(queue) > 0 {
			var next []string
			for _, p := range queue {
				for _, dep := range index.DirectDeps(p, s.tracked) {
					if !s.parsed[dep] {
						if i, ok := byPath[dep]; ok && inputs[i].warning == "" {
							s.parsed[dep] = true
							next = append(next, dep)
						}
					}
				}
			}
			if len(next) == 0 {
				break
			}
			if rev == "" {
				for _, p := range next {
					if b, e := workingFile(p); e == nil {
						_ = index.Add(p, b)
					}
				}
			} else {
				var need []int
				for _, p := range next {
					i := byPath[p]
					if reuse != nil && len(inputs[i].oid) == 40 && reuse.oids[p] == inputs[i].oid && index.Reuse(reuse.index, p) {
						continue
					}
					need = append(need, i)
				}
				if len(need) > 0 {
					if err = blobs(len(need), func(k int) (string, int) { return inputs[need[k]].oid, inputs[need[k]].size }, func(k int, b []byte) {
						_ = index.Add(inputs[need[k]].path, b)
					}); err != nil {
						return nil, err
					}
				}
			}
			queue = next
		}
	}
	return s, nil
}

// parseWorking indexes seeds and their transitive dependencies in a working-tree snapshot.
func (s *snapshot) parseWorking(seeds map[string]bool, workers int) {
	if s.parsed == nil {
		return
	}
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	parseBatch := func(batch []string) {
		if len(batch) == 0 {
			return
		}
		jobs := make(chan string)
		var wg sync.WaitGroup
		for range min(workers, len(batch)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range jobs {
					if b, e := workingFile(p); e == nil {
						_ = s.index.Add(p, b)
					}
				}
			}()
		}
		for _, p := range batch {
			jobs <- p
		}
		close(jobs)
		wg.Wait()
	}
	var queue []string
	for p := range seeds {
		if !s.parsed[p] && !s.bad[p] && s.files[p] != "" {
			s.parsed[p] = true
			queue = append(queue, p)
		}
	}
	for len(queue) > 0 {
		parseBatch(queue)
		var next []string
		for _, p := range queue {
			for _, dep := range s.index.DirectDeps(p, s.tracked) {
				if !s.parsed[dep] && !s.bad[dep] && s.files[dep] != "" {
					s.parsed[dep] = true
					next = append(next, dep)
				}
			}
		}
		queue = next
	}
}

// baseTreeOIDs reads only the tree metadata for base (no blobs, no parsing).
func baseTreeOIDs(base string) (oids map[string]string, bad map[string]bool, err error) {
	list, err := git("ls-tree", "-rlz", base, "--", ".")
	if err != nil {
		return nil, nil, err
	}
	oids = map[string]string{}
	bad = map[string]bool{}
	for _, entry := range strings.Split(list, "\x00") {
		header, path, ok := strings.Cut(entry, "\t")
		if !ok || excluded(path) {
			continue
		}
		cols := strings.Fields(header)
		if len(cols) < 3 || !strings.HasPrefix(cols[0], "100") {
			bad[path] = true
			continue
		}
		if graph.Language(path) == "" && filepath.Base(path) != "go.mod" {
			continue
		}
		size, e := strconv.Atoi(cols[3])
		if e != nil || size > fileLimit {
			bad[path] = true
			continue
		}
		oids[path] = cols[2]
	}
	return oids, bad, nil
}

func (s *snapshot) finish() error {
	s.lower = s.index.Lowerer(s.tracked)
	for path, affected := range s.index.ParseLoss() {
		s.warnings = append(s.warnings, fmt.Sprintf("%s: incomplete parse affects %d declarations", path, affected))
	}
	slices.Sort(s.warnings)
	return nil
}

// Read raw blobs by immutable object IDs. No Git filters, hooks or checkout.
func blobs(count int, source func(int) (string, int), emit func(int, []byte)) error {
	cmd := gitCommand("cat-file", "--batch")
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
		emit(i, b[:size])
	}
	in.Close()
	out.Close()
	wait := cmd.Wait()
	if err != nil {
		return err
	}
	return wait
}
