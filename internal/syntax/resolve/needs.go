package resolve

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Files knows the paths of one revision, before any of them is parsed.
type Files struct {
	paths *paths
	all   []string
	seen  map[string][]string
	byDir map[string][]string
}

// NewFiles prepares the lookups by path. support is the same as for New.
func NewFiles(tracked []string, support map[string][]byte) *Files {
	fs := &Files{paths: newPaths(tracked, support), all: slices.Sorted(slices.Values(tracked)), seen: map[string][]string{}, byDir: map[string][]string{}}
	for _, name := range fs.all {
		fs.byDir[path.Dir(name)] = append(fs.byDir[path.Dir(name)], name)
	}
	for _, s := range language.Surfaces() {
		for _, name := range fs.all {
			if slices.Contains(s.Extensions, path.Ext(name)) || suffixed(s.Rules.ImportPath, name) {
				fs.seen[s.Name] = append(fs.seen[s.Name], name)
			}
		}
	}
	return fs
}

// Needs lists the paths that the meaning of a tree can depend on directly, in
// order. It asks only where files are and never what they hold, so it can list
// too many. It does not list a file that changes the tree from outside, as one
// that gives a member another value does. Where files state their own names, that is every
// file of the surfaces that the tree can see. All such trees get the same
// slice, which can hold the tree itself and must not be changed.
func (fs *Files) Needs(t *syntax.Tree) []string {
	f := newFile(t)
	by := f.rules.ImportPath.By
	if by != language.Package && by != language.Relative && by != language.Directory {
		return fs.seen[t.Surface().Name]
	}
	n := &need{Files: fs, file: f, out: map[string]bool{}, dirs: map[string]bool{}}
	n.walk(f.root)
	switch by {
	case language.Directory:
		n.folder(path.Dir(f.path))
	case language.Package:
		n.above(f.path)
	}
	delete(n.out, f.path)
	return slices.Sorted(maps.Keys(n.out))
}

type need struct {
	*Files
	file  *file
	out   map[string]bool
	words map[string]bool
	dirs  map[string]bool // packages whose modules were looked for
}

func (n *need) folder(dir string) {
	for _, name := range n.byDir[dir] {
		if slices.Contains(n.file.tree.Surface().Extensions, path.Ext(name)) {
			n.out[name] = true
		}
	}
}

// above adds the files that stand for the packages around a module.
func (n *need) above(name string) {
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		for _, suffix := range n.file.rules.ImportPath.Suffixes {
			if strings.HasPrefix(suffix, "/") && n.paths.files[path.Join(dir, suffix)] {
				n.out[path.Join(dir, suffix)] = true
			}
		}
		if dir == "." || dir == "/" {
			return
		}
	}
}

func (n *need) walk(node syntax.Node) {
	rules := n.file.rules
	switch node.Kind() {
	case syntax.Import:
		at := node.One(syntax.PartPath)
		if at.Valid() && at.Kind() == syntax.Literal {
			n.path(rules.ImportPath.By, at.Literal().Value)
		}
	case syntax.Literal:
		// The text can name a declaration, as in patch("shop.price").
		text := node.Literal().Value
		switch rules.ImportPath.By {
		case language.Package:
			if strings.Contains(text, ".") && !strings.ContainsAny(text, " /\n") {
				n.path(language.Package, text)
			}
		case language.Relative: // or a file, as in mock("./price")
			if strings.HasPrefix(text, "./") || strings.HasPrefix(text, "../") || len(n.paths.packagesOf(text)) > 0 {
				n.path(language.Relative, text)
			}
		}
	case syntax.Call:
		callee, given := node.One(syntax.PartCallee), node.All(syntax.PartArguments)
		if !callee.Valid() || callee.Kind() != syntax.Name || len(given) == 0 {
			break
		}
		if by := rules.ImportCalls[callee.Name()]; by != "" && given[0].Kind() == syntax.Argument && given[0].One(syntax.PartValue).Kind() == syntax.Literal {
			n.path(by, given[0].One(syntax.PartValue).Literal().Value)
		}
	}
	for _, c := range node.Children() {
		n.walk(c)
	}
}

// path adds what an import path can name. Every start of a dotted path can be
// a module of its own.
func (n *need) path(by language.Choice, text string) {
	rule := n.file.rules.ImportPath
	if by == language.Relative && rule.By == by && !strings.HasPrefix(text, ".") {
		n.named(text)
		return
	}
	if by != language.Package {
		n.found(n.paths.find(by, rule, n.file.path, text))
		return
	}
	rest := strings.TrimLeft(text, ".")
	dots, parts := text[:len(text)-len(rest)], strings.Split(rest, ".")
	for i := range parts {
		n.found(n.paths.find(by, rule, n.file.path, dots+strings.Join(parts[:i+1], ".")))
	}
	if dots != "" {
		n.found(n.paths.find(by, rule, n.file.path, dots))
	}
}

// named adds what the name of a package can mean: all of a package of the same
// checkout, or the files that a configuration may give the name to.
func (n *need) named(text string) {
	rule := n.file.rules.ImportPath
	for _, dir := range n.paths.packagesOf(text) {
		for _, name := range n.all {
			if (dir == "." || strings.HasPrefix(name, dir+"/")) && suffixed(rule, name) {
				n.out[name] = true
			}
		}
	}
	for _, name := range n.paths.aliased(rule, text) {
		n.out[name] = true
	}
}

func (n *need) found(at found) {
	if at.folder != "" && n.file.rules.ImportPath.By == language.Directory {
		n.folder(at.folder)
		return
	}
	for _, name := range append([]string{at.file}, at.many...) {
		if name == "" || n.out[name] {
			continue
		}
		n.out[name] = true
		if n.file.rules.ImportPath.By == language.Package {
			n.above(name)
			if n.paths.isPackage(n.file.rules.ImportPath, path.Dir(name)) {
				n.inside(path.Dir(name))
			}
		}
	}
	if at.folder != "" {
		n.inside(at.folder)
	}
}

// inside adds the modules of a package that the file may reach as members: those
// whose name it writes anywhere.
func (n *need) inside(dir string) {
	if n.dirs[dir] {
		return
	}
	n.dirs[dir] = true
	if n.words == nil {
		n.words = map[string]bool{}
		var walk func(syntax.Node)
		walk = func(node syntax.Node) {
			if node.Kind() == syntax.Name || node.Kind() == syntax.Literal {
				for _, word := range strings.Split(textOf(node), ".") {
					n.words[word] = true
				}
			}
			for _, c := range node.Children() {
				walk(c)
			}
		}
		walk(n.file.root)
	}
	for word := range n.words {
		if word == "" || strings.Contains(word, "/") {
			continue // the text of a literal that is no name
		}
		got := n.paths.under(n.file.rules.ImportPath, dir, word)
		if got.folder != "" || got.file != "" && !n.out[got.file] {
			n.found(got)
		}
	}
}

// suffixed reports whether an import path can mean a file, going by its suffix.
func suffixed(rule language.ImportPath, name string) bool {
	return slices.ContainsFunc(rule.Suffixes, func(s string) bool { return s != "" && strings.HasSuffix(name, s) })
}
