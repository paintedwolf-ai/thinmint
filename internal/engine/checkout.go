package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// checkout locates the work tree. Every path in a snapshot, identity or report
// is slash-separated and relative to root. Only command-line arguments resolve
// from the working directory.
type checkout struct{ root, prefix string }

func openCheckout() (checkout, error) {
	root, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	prefix, err := git("rev-parse", "--show-prefix")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	c := checkout{root: filepath.FromSlash(strings.TrimSuffix(root, "\n")), prefix: strings.TrimSuffix(strings.TrimSuffix(prefix, "\n"), "/")}
	if resolved, err := filepath.EvalSymlinks(c.root); err == nil {
		c.root = resolved
	}
	return c, nil
}

func (c checkout) file(rel string) string { return filepath.Join(c.root, filepath.FromSlash(rel)) }

// relative names an argument from the repository root. Parent directories are
// resolved. A final symbolic link inside the checkout keeps its own name.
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

// ResolvePaths converts path arguments to repository-relative paths. Without
// arguments the working directory is selected, or everything at the root.
func ResolvePaths(args []string) ([]string, error) {
	c, err := openCheckout()
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		if c.prefix == "" {
			return nil, nil
		}
		return []string{c.prefix}, nil
	}
	var out []string
	for _, arg := range args {
		rel, ok := c.relative(arg)
		if arg == "" || !ok {
			return nil, fmt.Errorf("path %q is outside the repository", arg)
		}
		if !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out, nil
}

// ResolveDeclaration converts the path of a PATH::TEST argument.
func ResolveDeclaration(target string) (string, error) {
	path, test, ok := strings.Cut(target, "::")
	if !ok || path == "" || test == "" {
		return "", fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	paths, err := ResolvePaths([]string{path})
	if err != nil {
		return "", err
	}
	return paths[0] + "::" + test, nil
}

// BaseFileStatus classifies the result of looking up a path at a base revision.
type BaseFileStatus int

const (
	BaseFilePresent BaseFileStatus = iota
	BaseFileAbsent
	BaseFileExternal
	BaseFileUnreadable
)

// ReadBaseModules reads the YAML and JSON modules that an explicit file or
// directory argument named at rev. A path outside the checkout has no base
// version. Missing history or an unusable entry is unreadable, with an error,
// and never a known absence.
func ReadBaseModules(rev, arg string) ([]query.Source, BaseFileStatus, error) {
	c, err := openCheckout()
	if err != nil {
		return nil, BaseFileUnreadable, err
	}
	rel, ok := c.relative(arg)
	if !ok {
		return nil, BaseFileExternal, nil
	}
	commit, err := commitRevision(rev)
	if err != nil {
		return nil, BaseFileUnreadable, err
	}
	entries, err := treeEntries(commit, rel)
	if err != nil {
		return nil, BaseFileUnreadable, err
	}
	if rel == "." || len(entries) == 1 && entries[0].mode == "040000" {
		dir := rel + "/"
		if rel == "." {
			dir = ""
		}
		children, err := treeEntries(commit, dir)
		if err != nil {
			return nil, BaseFileUnreadable, err
		}
		entries = slices.DeleteFunc(children, func(e treeEntry) bool { return e.mode == "040000" || !docload.Supported(e.path) })
	}
	if len(entries) == 0 {
		return nil, BaseFileAbsent, nil
	}
	var out []query.Source
	for _, e := range entries {
		if !strings.HasPrefix(e.mode, "100") {
			return nil, BaseFileUnreadable, fmt.Errorf("%s is not a regular file at the base", e.path)
		}
		data, err := git("cat-file", "blob", e.oid)
		if err != nil {
			return nil, BaseFileUnreadable, err
		}
		out = append(out, query.Source{Name: e.path, Data: []byte(data)})
	}
	return out, BaseFilePresent, nil
}

type treeEntry struct{ mode, oid, path string }

// treeEntries lists one path of a commit, or the children of a directory
// named with a trailing slash. An empty path lists the root.
func treeEntries(commit, path string) ([]treeEntry, error) {
	args := []string{"-z", "--full-tree", commit}
	if path != "" {
		args = append(args, "--", path)
	}
	list, err := git("ls-tree", args...)
	if err != nil {
		return nil, err
	}
	var out []treeEntry
	for _, line := range strings.Split(list, "\x00") {
		header, name, ok := strings.Cut(line, "\t")
		if cols := strings.Fields(header); ok && len(cols) == 3 {
			out = append(out, treeEntry{mode: cols[0], oid: cols[2], path: name})
		}
	}
	return out, nil
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}
