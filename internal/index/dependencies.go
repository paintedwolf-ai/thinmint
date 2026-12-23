package index

import (
	"maps"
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

// links is what joins a file to those that it depends on. Where files declare
// their own names, all files of a surface share one list.
type links struct {
	needs, users []string
	changes      bool // a user can change the meaning of what it needs
}

// Affected lists the files whose meaning can differ because of the changed
// paths, and these paths. Only the index that has a file knows its links, so a
// caller that compares two revisions asks both: one knows what was removed, the
// other what was added.
//
// It goes both ways. After price.rate = 3 in one file, whoever reads price gets
// another answer, so a file can change all that it depends on.
func (x *Index) Affected(changed map[string]bool) map[string]bool {
	x.mu.Lock()
	trees := maps.Clone(x.trees)
	x.mu.Unlock()
	out := map[string]bool{}
	var queue []string
	reach := func(names []string) {
		for _, name := range names {
			if !out[name] {
				out[name] = true
				queue = append(queue, name)
			}
		}
	}
	for name, is := range changed {
		if !is {
			continue
		}
		reach([]string{name})
		if resolve.Support(name) {
			reach(slices.Collect(maps.Keys(trees))) // it says what import paths mean
		}
	}
	if len(queue) == 0 {
		return out
	}
	for _, name := range x.tracked {
		if trees[name] == nil && x.source(name) {
			reach([]string{name}) // it can depend on anything
		}
	}

	of := map[string][]*links{}
	join := func(name string, needs []string, changes bool, l *links) *links {
		if l == nil {
			l = &links{needs: needs, changes: changes}
			for _, need := range needs {
				of[need] = append(of[need], l)
			}
		}
		l.users = append(l.users, name)
		if changes {
			of[name] = append(of[name], l)
		}
		return l
	}
	files, shared := x.paths(), map[*string]*links{}
	for name, t := range trees {
		if needs := files.Needs(t); len(needs) > 0 {
			shared[&needs[0]] = join(name, needs, true, shared[&needs[0]])
		}
		join(name, x.outward(t), false, nil)
	}
	for len(queue) > 0 {
		name := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, l := range of[name] {
			if l.users != nil {
				reach(l.users)
				if l.changes {
					reach(l.needs)
				}
				l.users = nil
			}
		}
	}
	return out
}
