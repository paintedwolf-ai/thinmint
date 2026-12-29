package core

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

const fileLimit = 4 << 20

var errMissing = errors.New("missing from the work tree")

// gitLocalEnvVars lists Git repository-selection variables that override Cmd.Dir.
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

type gitSubcmd string

const (
	gitRevParse gitSubcmd = "rev-parse"
	gitLsFiles  gitSubcmd = "ls-files"
	gitLsTree   gitSubcmd = "ls-tree"
	gitCatFile  gitSubcmd = "cat-file"
)

func allowedGitSubcmd(subcmd gitSubcmd) bool {
	switch subcmd {
	case gitRevParse, gitLsFiles, gitLsTree, gitCatFile:
		return true
	}
	return false
}

func forbiddenGitFlag(arg string) bool {
	if arg == "--" {
		return false
	}
	for _, flag := range []string{"--textconv", "--filters", "--ext-diff"} {
		if arg == flag || strings.HasPrefix(arg, flag+"=") {
			return true
		}
	}
	return false
}

// gitCommand isolates Git from repository configuration, hooks, fsmonitor,
// external protocols, lazy fetch, and inherited repo-selection env vars.
// It rejects unknown subcommands and dangerous flags before creating a command.
func gitCommand(subcmd gitSubcmd, dir string, args ...string) (*exec.Cmd, error) {
	if !allowedGitSubcmd(subcmd) {
		return nil, fmt.Errorf("disallowed git subcommand %q", subcmd)
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if forbiddenGitFlag(arg) {
			return nil, fmt.Errorf("disallowed git flag %q", arg)
		}
	}
	full := append([]string{"--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", string(subcmd)}, args...)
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
	return c, nil
}

func runGitCmd(subcmd gitSubcmd, dir string, args ...string) (string, error) {
	cmd, err := gitCommand(subcmd, dir, args...)
	if err != nil {
		return "", err
	}
	b, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("git %s failed: %w: %s", subcmd, err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s failed: %w", subcmd, err)
	}
	return string(b), nil
}

// checkout locates a Git work tree and guards file reads against symlinks,
// special files, and oversized files.
type checkout struct {
	root         string
	prefix       string
	dir          string
	objectFormat string
}

func openCheckout(dir string) (checkout, error) {
	root, err := runGitCmd(gitRevParse, dir, "--show-toplevel")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	prefix, err := runGitCmd(gitRevParse, dir, "--show-prefix")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	format, err := runGitCmd(gitRevParse, dir, "--show-object-format")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	c := checkout{
		root:         filepath.FromSlash(strings.TrimSuffix(root, "\n")),
		prefix:       strings.TrimSuffix(strings.TrimSuffix(prefix, "\n"), "/"),
		dir:          dir,
		objectFormat: strings.TrimSpace(format),
	}
	if resolved, err := filepath.EvalSymlinks(c.root); err == nil {
		c.root = resolved
	}
	return c, nil
}

func (c checkout) file(rel string) string { return filepath.Join(c.root, filepath.FromSlash(rel)) }

func (c checkout) relative(arg string) (string, bool) {
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(c.file(c.prefix), abs)
	}
	abs = filepath.Clean(abs)
	candidates := []string{abs}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		candidates[0] = filepath.Join(parent, filepath.Base(abs))
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		candidates = append(candidates, resolved)
	}
	for _, candidate := range candidates {
		if rel, err := filepath.Rel(c.root, candidate); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

// workingFile reads a repository-relative path without following links,
// refusing nonregular files and files larger than 4 MiB.
func readRegularFile(root, rel string) ([]byte, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return nil, fmt.Errorf("outside root")
	}
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		info, e := os.Lstat(filepath.Join(root, filepath.FromSlash(d)))
		if errors.Is(e, os.ErrNotExist) {
			return nil, errMissing
		}
		if e != nil || !info.IsDir() {
			return nil, fmt.Errorf("unsafe parent")
		}
	}
	name := filepath.Join(root, filepath.FromSlash(rel))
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

func (c checkout) workingFile(rel string) ([]byte, error) {
	return readRegularFile(c.root, rel)
}

// workingOID hashes a working-tree entry without following symlinks and without
// loading oversized regular files into memory. It returns (oid, mode, err).
func (c checkout) workingOID(rel string) (string, string, error) {
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", "", fmt.Errorf("outside root")
	}
	for d := path.Dir(rel); d != "."; d = path.Dir(d) {
		info, e := os.Lstat(filepath.Join(c.root, filepath.FromSlash(d)))
		if errors.Is(e, os.ErrNotExist) {
			return "", "", errMissing
		}
		if e != nil || !info.IsDir() {
			return "", "", fmt.Errorf("unsafe parent")
		}
	}
	name := filepath.Join(c.root, filepath.FromSlash(rel))
	info, e := os.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return "", "", errMissing
	}
	if e != nil {
		return "", "", e
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, e := os.Readlink(name)
		if e != nil {
			return "", "", e
		}
		return blobOID(c.objectFormat, []byte(target)), "120000", nil
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("nonregular")
	}
	f, e := os.Open(name)
	if e != nil {
		return "", "", e
	}
	defer f.Close()
	oid, e := blobOIDReader(c.objectFormat, f, info.Size())
	if e != nil {
		return "", "", e
	}
	return oid, "100644", nil
}

func blobOIDReader(format string, r io.Reader, size int64) (string, error) {
	var h hash.Hash
	if format == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	fmt.Fprintf(h, "blob %d\x00", size)
	n, err := io.Copy(h, r)
	if err != nil {
		return "", err
	}
	if n != size {
		return "", fmt.Errorf("file changed during scan")
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func commitRevision(dir, ref string) (string, error) {
	out, err := runGitCmd(gitRevParse, dir, "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%q does not name a commit", ref)
	}
	return strings.TrimSpace(out), nil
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

// excluded reports whether a repository-relative slash path is under a skipped
// directory (single owner for both full and changed scans).
func excluded(relPath string) bool {
	for _, part := range strings.Split(relPath, "/") {
		switch part {
		case ".git", "third_party", "vendor", "node_modules", "testdata", "target", ".venv", "venv", "__pycache__":
			return true
		}
	}
	return false
}

type treeEntry struct {
	mode string
	oid  string
	path string
	size int
	err  error
}

// lsTree lists all entries of commit via `git ls-tree -rlz --full-tree`.
func lsTree(dir, commit string) (map[string]treeEntry, error) {
	list, err := runGitCmd(gitLsTree, dir, "-rlz", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	out := map[string]treeEntry{}
	for list != "" {
		line, rest, terminated := strings.Cut(list, "\x00")
		if line == "" && !terminated {
			break
		}
		header, name, ok := strings.Cut(line, "\t")
		if !ok || name == "" {
			list = rest
			continue
		}
		cols := strings.Fields(header)
		if len(cols) < 4 {
			return nil, fmt.Errorf("invalid Git tree entry for %q", name)
		}
		e := treeEntry{mode: cols[0], oid: cols[2], path: name}
		if strings.HasPrefix(e.mode, "100") {
			sz, parseErr := strconv.Atoi(cols[3])
			if parseErr != nil {
				e.err = fmt.Errorf("invalid size")
			} else if sz > fileLimit {
				e.err = fmt.Errorf("larger than 4 MiB")
			} else {
				e.size = sz
			}
		} else {
			e.err = fmt.Errorf("nonregular")
		}
		out[name] = e
		list = rest
	}
	return out, nil
}

// readBlobs fetches exact blob contents via `git cat-file --batch` without
// invoking textconv or filters.
func readBlobs(dir string, count int, source func(int) (string, int), emit func(int, []byte) error) error {
	if count == 0 {
		return nil
	}
	cmd, err := gitCommand(gitCatFile, dir, "--batch")
	if err != nil {
		return err
	}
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
