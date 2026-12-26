package resolve

import (
	"iter"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// paths finds the files that import paths name. It knows only where files are,
// so it also works before they are parsed.
type paths struct {
	files     map[string]bool
	folders   map[string]bool     // directories that hold a file at any depth
	byBase    map[string][]string // files by their last element
	byFolder  map[string][]string // directories by their last element
	roots     []root              // module prefixes from manifests, the longest first
	crates    map[string][]string // directories by the name that other code uses for them
	libraries map[string]string   // the file of the library that a directory holds, from there
	packaging map[string]bool     // directories with project packaging metadata

	packages map[string][]string // directories by the name of the package they hold
	mains    map[string]string   // the file that the manifest of a directory names
	configs  map[string]config   // what each configuration says of paths without a dot
}

// root is a directory that holds a module, under the prefix of its import
// paths. One that a manifest puts in place of another holds only below the
// directory of that manifest, and has no directory if it is outside the tree.
type root struct {
	prefix, dir string
	replaces    bool
	within      string
}

// found is what an import path names. An empty one means that the path names
// nothing in the tree.
type found struct {
	file    string
	folder  string   // a directory without a file of its own
	many    []string // files that it could be
	reason  string   // why nothing can be said
	assumed string   // a directory that has to be searched for this to hold
}

const (
	configured = "the project's configuration can give this path any meaning"
	published  = "the manifest of a package in the tree says which file this is"
	missing    = "the tree holds the package but not this part of it"
	beyond     = "the path leads out of the outermost package"
	library    = "the language has a module of this name, and the tree has another"
)

func (f found) none() bool {
	return f.file == "" && f.folder == "" && f.many == nil && f.reason == ""
}

func newPaths(files []string, support map[string][]byte, packages bool) *paths {
	ps := &paths{files: map[string]bool{}, folders: map[string]bool{}, byBase: map[string][]string{}, crates: map[string][]string{}, libraries: map[string]string{}, packaging: map[string]bool{}, packages: map[string][]string{}, configs: map[string]config{}, mains: map[string]string{}}
	if packages {
		ps.byFolder = map[string][]string{}
	}
	for _, f := range files {
		ps.files[f] = true
		ps.byBase[path.Base(f)] = append(ps.byBase[path.Base(f)], f)
		for dir := path.Dir(f); !ps.folders[dir]; dir = path.Dir(dir) {
			ps.folders[dir] = true
			if packages {
				base := path.Base(dir)
				ps.byFolder[base] = append(ps.byFolder[base], dir)
			}
		}
	}
	for name, data := range support {
		ps.manifest(name, data)
	}
	whole := map[string]config{}
	for name := range ps.configs {
		whole[name] = ps.whole(name)
	}
	ps.configs = whole
	slices.SortFunc(ps.roots, func(a, b root) int {
		if len(a.prefix) != len(b.prefix) {
			return len(b.prefix) - len(a.prefix)
		}
		if a.replaces != b.replaces {
			return map[bool]int{true: -1, false: 1}[a.replaces]
		}
		return strings.Compare(a.dir, b.dir)
	})
	return ps
}

// find gives what a path means in a file.
func (ps *paths) find(by language.Choice, rule language.ImportPath, from, text string) found {
	if got := ps.mapped(rule, from, text); !got.none() {
		return got
	}
	for _, start := range rule.Configured {
		if strings.HasPrefix(text, start) {
			return found{reason: configured}
		}
	}
	switch by {
	case language.Relative:
		if rule.By == language.Relative && !dotted(text) {
			if len(ps.packagesOf(text)) > 0 {
				return found{reason: published}
			}
			return found{} // the name of a package
		}
		return ps.at(rule, path.Join(path.Dir(from), text))
	case language.Package:
		return ps.dotted(rule, from, text)
	case language.Directory:
		return ps.directory(rule, from, text)
	case language.Include:
		if at := path.Join(path.Dir(from), text); ps.files[at] {
			return found{file: at}
		}
	}
	got := ps.below(rule, text)
	if top, _, _ := strings.Cut(text, "/"); !got.none() && by == language.Root && slices.Contains(rule.Library.Modules, top) {
		return found{reason: library}
	}
	return got
}

// at finds the file that a path names, where a suffix can be missing or stand
// for another.
func (ps *paths) at(rule language.ImportPath, base string) found {
	for _, suffix := range slices.Sorted(maps.Keys(rule.Replaces)) {
		stem, ok := strings.CutSuffix(base, suffix)
		if !ok {
			continue
		}
		var all []string
		for _, other := range rule.Replaces[suffix] {
			if ps.files[stem+other] {
				all = append(all, stem+other)
			}
		}
		switch {
		case len(all) == 0:
			continue
		case all[0] == base || !slices.Contains(all, base):
			return found{file: all[0]}
		}
		return found{many: all} // tools differ on which of them wins
	}
	if ps.files[base] {
		return found{file: base}
	}
	for _, suffix := range rule.Suffixes {
		if main := ps.mains[base]; main != "" && strings.HasPrefix(suffix, "/") {
			if got := ps.at(rule, main); got.reason == "" {
				return got
			}
		}
		if name := path.Clean(base + suffix); suffix != "" && ps.files[name] {
			return found{file: name}
		}
	}
	return found{reason: "the tree has no file at this path"}
}

// below finds a path under any directory of the tree.
func (ps *paths) below(rule language.ImportPath, text string) found {
	var all []string
	for _, suffix := range append([]string{""}, rule.Suffixes...) {
		name := path.Clean(text + suffix)
		for _, f := range ps.byBase[path.Base(name)] {
			if (f == name || strings.HasSuffix(f, "/"+name)) && !slices.Contains(all, f) {
				all = append(all, f)
			}
		}
	}
	if len(all) == 1 {
		return found{file: all[0]}
	}
	return found{many: all}
}

// directory finds the directory that a path names under the prefix of a manifest,
// or below a directory around the file that holds copies of other packages.
func (ps *paths) directory(rule language.ImportPath, from, text string) found {
	for _, r := range ps.roots {
		rest, ok := strings.CutPrefix(text+"/", r.prefix+"/")
		if !ok || r.replaces && !inside(from, r.within) {
			continue
		}
		if r.dir == "" {
			return found{reason: "the module is replaced from outside the tree"}
		}
		if dir := path.Join(r.dir, rest); ps.folders[dir] && !ps.ofAnother(r, dir) {
			return found{folder: dir}
		}
		return found{reason: missing}
	}
	for dir := path.Dir(from); ; dir = path.Dir(dir) {
		for _, name := range rule.Bundled {
			if at := path.Join(dir, name, text); ps.folders[at] {
				return found{folder: at}
			}
		}
		if dir == "." {
			return found{}
		}
	}
}

// ofAnother says that a directory below a module belongs to a module of its own.
func (ps *paths) ofAnother(r root, dir string) bool {
	return slices.ContainsFunc(ps.roots, func(o root) bool {
		return !o.replaces && o.dir != r.dir && inside(o.dir, r.dir) && (dir == o.dir || inside(dir, o.dir))
	})
}

// dotted finds a path of a package, whose parts are directories below a source
// root. Leading dots go up from the package of the file. That a directory around
// the source root of the file is searched too is an assumption.
func (ps *paths) dotted(rule language.ImportPath, from, text string) found {
	rest := strings.TrimLeft(text, ".")
	parts := strings.ReplaceAll(rest, ".", "/")
	if up := len(text) - len(rest); up > 0 {
		dir := path.Dir(from)
		for range up - 1 {
			if dir == "." {
				return found{reason: beyond}
			}
			dir = path.Dir(dir)
		}
		if dir == "." && !ps.isPackage(rule, dir) {
			return found{reason: beyond}
		}
		if got := ps.under(rule, dir, parts); !got.none() {
			return got
		}
		return found{reason: missing}
	}
	own := ps.sourceRoot(rule, from)
	top, _, nested := strings.Cut(parts, "/")
	for dir := own; ; dir = path.Dir(dir) {
		if got := ps.under(rule, dir, parts); !got.none() {
			if dir != own && slices.Contains(rule.Library.Modules, top) {
				return found{reason: library}
			}
			if dir != own {
				got.assumed = dir
			}
			return ps.alternatives(rule, from, own, parts, got)
		}
		if nested && ps.isPackage(rule, path.Join(dir, top)) {
			return found{reason: missing}
		}
		if dir == "." {
			break
		}
	}
	got := ps.alternatives(rule, from, own, parts, found{})
	if !got.none() && slices.Contains(rule.Library.Modules, top) {
		return found{reason: library}
	}
	return got
}

func inside(file, dir string) bool { return dir == "." || strings.HasPrefix(file, dir+"/") }

// under finds a module below one source root.
func (ps *paths) under(rule language.ImportPath, dir, parts string) found {
	base := path.Join(dir, parts)
	var beside string
	for _, suffix := range rule.Suffixes {
		if !ps.files[base+suffix] {
			continue
		}
		if strings.HasPrefix(suffix, "/") { // a package wins over a file beside it
			return found{file: base + suffix}
		}
		beside = base + suffix
	}
	if beside != "" {
		return found{file: beside}
	}
	if ps.folders[base] && base != "." {
		return found{folder: base}
	}
	return found{}
}

func (ps *paths) isPackage(rule language.ImportPath, dir string) bool {
	return slices.ContainsFunc(rule.Suffixes, func(s string) bool { return strings.HasPrefix(s, "/") && ps.files[path.Join(dir, s)] })
}

// sourceRoot is the directory that holds the outermost package of a file.
func (ps *paths) sourceRoot(rule language.ImportPath, from string) string {
	dir := path.Dir(from)
	for dir != "." && ps.isPackage(rule, dir) {
		dir = path.Dir(dir)
	}
	return dir
}

// A setup.py inside a package can be a module of that package.
func (ps *paths) projectRoot(rule language.ImportPath, dir string) bool {
	return ps.packaging[dir] || ps.files[path.Join(dir, "setup.py")] && !ps.isPackage(rule, dir)
}

// packageRoots visits each possible parent of the first import segment once.
// A directory and the module beside it share a root and have local precedence.
func (ps *paths) packageRoots(rule language.ImportPath, top string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, dir := range ps.byFolder[top] {
			if !yield(path.Dir(dir)) {
				return
			}
		}
		for _, suffix := range rule.Suffixes {
			for _, file := range ps.byBase[top+suffix] {
				if !ps.folders[strings.TrimSuffix(file, suffix)] && !yield(path.Dir(file)) {
					return
				}
			}
		}
	}
}

// A regular package can hide another root's module even when the package
// lacks that module. A namespace directory alone cannot.
func (ps *paths) competing(rule language.ImportPath, dir, parts string) string {
	for parts != "." && parts != "/" {
		if file := ps.under(rule, dir, parts).file; file != "" {
			return file
		}
		parts = path.Dir(parts)
	}
	return ""
}

// Only nearby roots can cast doubt on a local or ancestor match. With no
// such match even a distant implementation can make a search ambiguous.
func (ps *paths) alternatives(rule language.ImportPath, from, own, parts string, local found) found {
	top, _, _ := strings.Cut(parts, "/")
	chosen := own
	if local.assumed != "" {
		chosen = local.assumed
	}
	var fits []string
	var searched string
	for dir := range ps.packageRoots(rule, top) {
		if dir == chosen || ps.isPackage(rule, dir) && !ps.projectRoot(rule, dir) {
			continue
		}
		parent := path.Dir(dir)
		near := own == parent || inside(own, parent)
		var file string
		switch {
		case local.none():
			file = ps.under(rule, dir, parts).file
			if file != "" && (near || ps.projectRoot(rule, dir)) {
				searched = dir
			}
		case near:
			// A namespace portion cannot displace the importer's own package.
			if inside(from, path.Join(own, top)) && ps.under(rule, dir, top).file == "" {
				continue
			}
			file = ps.competing(rule, dir, parts)
		}
		if file != "" {
			fits = append(fits, file)
		}
	}
	if !local.none() {
		if len(fits) == 0 {
			return local
		}
		if local.file != "" {
			fits = append(fits, local.file)
		}
	}
	if len(fits) == 1 && searched != "" {
		return found{file: fits[0], assumed: searched}
	}
	return found{many: fits}
}

// around lists the files that stand for the packages around a module. They run
// before it.
func (ps *paths) around(rule language.ImportPath, name string) (out []string) {
	if rule.By != language.Package {
		return nil
	}
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		for _, suffix := range rule.Suffixes {
			if strings.HasPrefix(suffix, "/") && ps.files[path.Join(dir, suffix)] {
				out = append(out, path.Join(dir, suffix))
			}
		}
		if dir == "." || dir == "/" {
			return out
		}
	}
}
