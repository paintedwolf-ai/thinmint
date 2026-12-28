package resolve

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// shows reports whether another file can name what a file declares. It decides
// only between packages that directories make.
func (f *file) shows(d *decl, to *file) bool {
	if f.rules.ImportPath.By != language.Directory || f == to {
		return true
	}
	beside := path.Dir(f.path) == path.Dir(to.path)
	if beside && f.root.Attr(syntax.AttrName) == to.root.Attr(syntax.AttrName) {
		return !f.excluded && !to.excluded
	}
	if f.excluded || f.tests() && !(beside && to.tests()) {
		return false
	}
	first, _ := utf8.DecodeRuneInString(d.name)
	return !f.rules.ImportExports.Capital || unicode.IsUpper(first)
}

// tests reports whether a file is only built with the tests of its directory.
func (f *file) tests() bool {
	return f.rules.ImportPath.TestOnly(f.path)
}

// ignored reports whether no build reads a file with this name.
func (f *file) ignored() bool {
	return slices.ContainsFunc(f.rules.ImportPath.Ignored, func(s string) bool { return strings.HasPrefix(path.Base(f.path), s) })
}

// prune forgets what is declared in an arm that no build with tests has.
func (f *file) prune() {
	for _, s := range f.scopes {
		s.remove(func(d *decl) bool { return WithTests.never(d.from) })
	}
}

// accessible proves access to an inherent method from the calling module.
// A visibility modifier may grant access to only part of the module tree.
func (p *Program) accessible(d *decl, at syntax.Node) bool {
	fn := d.node()
	if fn.Has(syntax.IsPublic) {
		switch fn.Attr(syntax.AttrAccess) {
		case "":
			return true
		case "crate":
			if fn.Tree() == at.Tree() {
				return true
			}
			roots := p.rootsOf(fn, map[syntax.Node]bool{})
			from := p.rootsOf(at, map[syntax.Node]bool{})
			return len(roots) == 1 && slices.Equal(roots, from)
		}
	}
	mod := moduleAround(d.home)
	for steps := 0; steps <= len(p.modules.above); steps++ {
		if inScope(at, mod) {
			return true
		}
		f := p.fileOf(at)
		above := p.modules.above[f]
		if len(above) != 1 || p.modules.roots[f] || p.modules.files[above[0]] != f.path {
			return false
		}
		at = above[0]
	}
	return false
}
