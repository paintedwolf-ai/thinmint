package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// checkout locates the work tree. Every path in a snapshot, identity or report
// is slash-separated and relative to root. Only command-line arguments resolve
// from the working directory.
type checkout struct{ root, prefix, dir, objectFormat string }

func openCheckout(dir string) (checkout, error) {
	root, err := git("rev-parse", dir, "--show-toplevel")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	prefix, err := git("rev-parse", dir, "--show-prefix")
	if err != nil {
		return checkout{}, fmt.Errorf("a Git work tree is required: %w", err)
	}
	format, err := git("rev-parse", dir, "--show-object-format")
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
	c, err := openCheckout("")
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

// ErrBaseModuleLimit prevents an oversized base bundle from being treated as
// an ordinary acknowledgement file that the operator is trying to repair.
var ErrBaseModuleLimit = errors.New("base acknowledgement limit exceeded")

// ReadBaseModules reads the YAML and JSON modules that an explicit file or
// directory argument named at rev. A path outside the checkout has no base
// version. Missing history or an unusable entry is unreadable, with an error,
// and never a known absence.
func ReadBaseModules(rev, arg string) ([]query.Source, BaseFileStatus, error) {
	c, err := openCheckout("")
	if err != nil {
		return nil, BaseFileUnreadable, err
	}
	rel, ok := c.relative(arg)
	if !ok {
		return nil, BaseFileExternal, nil
	}
	commit, err := commitRevision(c.dir, rev)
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
	limits := docload.DefaultLimits()
	if len(entries) > limits.MaxModules {
		return nil, BaseFileUnreadable, fmt.Errorf("%w: %d modules, maximum %d", ErrBaseModuleLimit, len(entries), limits.MaxModules)
	}
	// Validate the entire selection before requesting any object contents.
	sizes := make([]int, len(entries))
	total := 0
	for i, e := range entries {
		size, err := e.moduleSize(limits.MaxFile)
		if err != nil {
			return nil, BaseFileUnreadable, err
		}
		total += size
		if total > limits.MaxBundle {
			return nil, BaseFileUnreadable, fmt.Errorf("%w: %d bytes, maximum %d", ErrBaseModuleLimit, total, limits.MaxBundle)
		}
		sizes[i] = size
	}
	out := make([]query.Source, len(entries))
	err = blobs(c.dir, len(entries), func(i int) (string, int) {
		return entries[i].oid, sizes[i]
	}, func(i int, data []byte) error {
		out[i] = query.Source{Name: entries[i].path, Data: data}
		return nil
	})
	if err != nil {
		return nil, BaseFileUnreadable, err
	}
	return out, BaseFilePresent, nil
}

type treeEntry struct{ mode, oid, path, size string }

func (e treeEntry) moduleSize(limit int) (int, error) {
	if !strings.HasPrefix(e.mode, "100") {
		return 0, fmt.Errorf("%s is not a regular file at the base", e.path)
	}
	size, err := strconv.ParseUint(e.size, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: unavailable base object size", e.path)
	}
	if size > uint64(limit) {
		return 0, fmt.Errorf("%w: %s has size %d, maximum %d bytes", ErrBaseModuleLimit, e.path, size, limit)
	}
	return int(size), nil
}

// treeEntries lists one path of a commit, or the children of a directory
// named with a trailing slash. An empty path lists the root.
func treeEntries(commit, path string) ([]treeEntry, error) {
	args := []string{"-lz", "--full-tree", commit}
	if path != "" {
		args = append(args, "--", path)
	}
	list, err := git("ls-tree", "", args...)
	if err != nil {
		return nil, err
	}
	return parseTreeEntries(list)
}

func parseTreeEntries(list string) ([]treeEntry, error) {
	var out []treeEntry
	for list != "" {
		line, rest, terminated := strings.Cut(list, "\x00")
		header, name, ok := strings.Cut(line, "\t")
		cols := strings.Fields(header)
		if !terminated || !ok || name == "" || len(cols) != 4 || strings.HasPrefix(cols[0], "100") && cols[1] != "blob" {
			return nil, fmt.Errorf("invalid Git tree entry for base acknowledgements")
		}
		out = append(out, treeEntry{mode: cols[0], oid: cols[2], path: name, size: cols[3]})
		list = rest
	}
	return out, nil
}
