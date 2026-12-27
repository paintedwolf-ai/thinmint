package resolve

import (
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A space collects files of one package in a directory.
type space struct {
	name  string
	parts []part
	only  *file // the one file that can ever be in it
}

// part is one file, namespace or class that declares names of a space.
type part struct {
	file *file
	node syntax.Node
}

func (f *file) splitName(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune(f.rules.NamePath.Separator, r) })
}

// folder is the module that a file's directory makes. Files of one directory
// can belong to two, as a Go package and its external tests do. A file that
// every build leaves out is a program of its own.
func (p *Program) folder(f *file) *space {
	dir, name := path.Dir(f.path), f.root.Attr(syntax.AttrName)
	for _, s := range p.byDir[dir] {
		if s.name == name && (s.only == f || s.only == nil && !f.excluded) {
			return s
		}
	}
	s := &space{name: name}
	if f.excluded {
		s.only = f
	}
	p.byDir[dir] = append(p.byDir[dir], s)
	return s
}

// sees reports whether the declarations of another file can be named in f. A
// surface sees its own files and those with a suffix that its paths can name.
func (f *file) sees(other *file) bool {
	if f.tree.Surface() == other.tree.Surface() {
		return true
	}
	return suffixed(f.rules.ImportPath, other.path)
}

func lastName(n syntax.Node) string {
	for n.Valid() {
		switch n.Kind() {
		case syntax.Name:
			return n.Name()
		case syntax.Type:
			if n.Attr(syntax.AttrForm) == "pointer" {
				n = first(n.All(syntax.PartArguments))
				continue
			}
			n = n.One(syntax.PartName)
		case syntax.Member:
			n = n.One(syntax.PartName)
		default:
			return ""
		}
	}
	return ""
}

func first(nodes []syntax.Node) syntax.Node {
	if len(nodes) == 0 {
		return syntax.Node{}
	}
	return nodes[0]
}
