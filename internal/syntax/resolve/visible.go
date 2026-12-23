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

// left reports whether every build leaves the whole file out, going by the
// names in the rule build.names.
func (f *file) left() bool {
	items := f.root.All(syntax.PartItems)
	if len(items) != 1 || items[0].Kind() != syntax.Branch || items[0].Attr(syntax.AttrDecided) != "build" {
		return false
	}
	return all(items[0].All(syntax.PartArms), func(arm syntax.Node) bool {
		holds, known := f.built(arm.One(syntax.PartTest))
		return known && !holds
	})
}

// built evaluates a build condition. known is false if it depends on a name
// that the rules do not give.
func (f *file) built(test syntax.Node) (holds, known bool) {
	if !test.Valid() {
		return true, true
	}
	switch test.Kind() {
	case syntax.Name:
		holds, known = f.rules.BuildNames[test.Name()]
		return holds, known
	case syntax.OperatorNode:
		ops, operands := test.Ops(), test.All(syntax.PartOperands)
		if len(ops) == 0 {
			break
		}
		switch ops[0] {
		case syntax.OpNot:
			holds, known = f.built(first(operands))
			return !holds, known
		case syntax.OpAnd, syntax.OpOr:
			decides := ops[0] == syntax.OpOr // one operand with this value is enough
			sure := true
			for _, o := range operands {
				holds, known := f.built(o)
				if known && holds == decides {
					return decides, true
				}
				sure = sure && known
			}
			return !decides, sure
		}
	}
	return false, false
}
