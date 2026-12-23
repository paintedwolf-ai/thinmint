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
	return slices.ContainsFunc(f.rules.ImportPath.Tests, func(s string) bool { return strings.HasSuffix(f.path, s) })
}

// ignored reports whether no build reads a file with this name.
func (f *file) ignored() bool {
	return slices.ContainsFunc(f.rules.ImportPath.Ignored, func(s string) bool { return strings.HasPrefix(path.Base(f.path), s) })
}

// prune forgets what is declared in an arm that no build with tests has.
func (f *file) prune() {
	b := builds(f.rules.BuildNames)
	for _, s := range f.scopes {
		for name, ds := range s.names {
			s.names[name] = slices.DeleteFunc(ds, func(d *decl) bool { return b.never(d.from) })
		}
	}
}
