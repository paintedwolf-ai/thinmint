package engine

import (
	"bufio"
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
	selected map[string]bool
	bad      map[string]bool
	tracked  map[string]bool
	// production maps each readable file to a digest of its production
	// source. Test-only files are absent.
	production map[string]string
	digest     string
	warnings   []string
	lower      func(string) []*graph.Test
	support    int
}

func gitCommand(args ...string) *exec.Cmd {
	c := exec.Command("git", append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	c.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	return c
}
func git(args ...string) (string, error) {
	b, e := gitCommand(args...).Output()
	if e != nil {
		return "", fmt.Errorf("git %s failed: %w", args[0], e)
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
func snapshotOf(rev string, paths []string, workers int, compiler bool, ts string, conventions *frameworks.Set) (*snapshot, error) {
	if ts != "" {
		prefix, err := git("rev-parse", "--show-prefix")
		if err != nil || prefix != "\n" && prefix != "" {
			return nil, fmt.Errorf("--typescript requires the checkout root")
		}
	}
	s := &snapshot{files: map[string]string{}, selected: map[string]bool{}, bad: map[string]bool{}}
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
		args := []string{"ls-files", "-z", "--"}
		if rev != "" {
			args = []string{"ls-tree", "-r", "--name-only", "-z", rev, "--"}
		}
		selected, e := git(append(args, paths...)...)
		if e != nil {
			return nil, fmt.Errorf("invalid path selection: %w", e)
		}
		for _, p := range strings.Split(selected, "\x00") {
			s.selected[p] = true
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
	index := graph.Index{Compiler: compiler, TypeScript: ts, Frameworks: conventions}
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	type job struct {
		i int
		b []byte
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
				}
				if e == nil {
					f.hash = fmt.Sprintf("%x", sha256.Sum256(j.b))
					e = index.Add(f.path, j.b)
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
		// Oversized blobs are never read. They stay in the source digest with
		// an empty hash, exactly as an oversized working file does.
		var readable []int
		for i := range inputs {
			if inputs[i].warning == "" {
				readable = append(readable, i)
			}
		}
		err = blobs(len(readable), func(i int) (string, int) { return inputs[readable[i]].oid, inputs[readable[i]].size }, func(i int, b []byte) { jobs <- job{readable[i], b} })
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
		fmt.Fprintf(h, "%d:%s%s", len(f.path), f.path, f.hash)
	}
	s.digest = fmt.Sprintf("%x", h.Sum(nil))
	s.production = index.Production()
	if err := index.BindTypeScript(); err != nil {
		return nil, err
	}
	s.lower = index.Lowerer(tracked)
	for path, affected := range index.ParseLoss() {
		s.warnings = append(s.warnings, fmt.Sprintf("%s: incomplete parse affects %d declarations", path, affected))
	}
	slices.Sort(s.warnings)
	return s, nil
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
