package index

import (
	"path"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// DirectDeps lists the other files that the meaning of a file can depend on
// directly, in order. It lists too many rather than too few. A file that was not
// added has none that are known.
func (x *Index) DirectDeps(name string) []string {
	x.mu.Lock()
	t := x.trees[name]
	x.mu.Unlock()
	if t == nil {
		return nil
	}
	near := x.outward(t)
	needs := slices.DeleteFunc(slices.Clone(x.paths().Needs(t)), func(p string) bool { return p == name || slices.Contains(near, p) })
	return slices.Sorted(slices.Values(append(needs, near...)))
}

// paths returns the resolver's view of the paths.
func (x *Index) paths() *resolve.Files {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.files == nil {
		x.files = resolve.NewFiles(x.tracked, x.support)
	}
	return x.files
}

// outward lists the files that a framework reads for a test without an import,
// as pytest does with conftest.py: those that a row names, from the directory of
// the test to the root.
func (x *Index) outward(t *syntax.Tree) []string {
	names := map[string]bool{}
	for _, table := range x.set.Tables() {
		if !slices.Contains(table.Surfaces, t.Surface().Name) {
			continue
		}
		for _, rows := range table.Lifecycle {
			for _, r := range rows {
				for _, name := range r.Searched {
					names[name] = true
				}
			}
		}
	}
	var out []string
	for dir := path.Dir(t.Path()); ; dir = path.Dir(dir) {
		for name := range names {
			if at := path.Join(dir, name); at != t.Path() && x.source(at) {
				out = append(out, at)
			}
		}
		if dir == "." || dir == "/" {
			return out
		}
	}
}

// source reports whether a path of the revision is source.
func (x *Index) source(name string) bool {
	_, tracked := slices.BinarySearch(x.tracked, name)
	_, source := language.ForPath(name)
	return tracked && source
}
