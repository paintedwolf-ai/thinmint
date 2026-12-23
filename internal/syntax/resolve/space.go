package resolve

import (
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// space is a package, namespace or open class: a name that several files or
// declarations can add to.
type space struct {
	name     string
	outer    *space
	children map[string]*space
	parts    []part
	only     *file // the one file that can ever be in it
}

// part is one file, namespace or class that declares names of a space.
type part struct {
	file *file
	node syntax.Node
}

// shares reports whether the declarations of a file belong to names that files
// state themselves, whatever the path of the file.
func (f *file) shares() bool {
	return f.rules.ImportPath.By == language.Declared || f.rules.ScopeFiles == language.Loaded
}

// packageName is the package that a file states for all of its declarations.
func (f *file) packageName() []string {
	return f.splitName(f.root.Attr(syntax.AttrName))
}

func (f *file) splitName(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool { return strings.ContainsRune(f.rules.NamePath.Separator, r) })
}

func (s *space) within(f *file, names []string) *space {
	for _, name := range names {
		key := f.spaceKey(name)
		child := s.children[key]
		if child == nil {
			if s.children == nil {
				s.children = map[string]*space{}
			}
			child = &space{name: name, outer: s}
			s.children[key] = child
		}
		s = child
	}
	return s
}

// spaceKey is the key of a package or namespace. It ignores case where the names of
// classes do.
func (f *file) spaceKey(name string) string { return f.folded(class, name) }

func (s *space) find(f *file, names []string) *space {
	for _, name := range names {
		if s = s.children[f.spaceKey(name)]; s == nil {
			return nil
		}
	}
	return s
}

// full is the names that lead to the space.
func (s *space) full() []string {
	if s.outer == nil {
		return nil
	}
	return append(s.outer.full(), s.name)
}

// declare adds a file, namespace or class, and those inside it.
func (s *space) declare(f *file, n syntax.Node) {
	s.parts = append(s.parts, part{f, n})
	own := f.scopes[n]
	if own == nil {
		return
	}
	for name, ds := range own.names {
		for _, d := range ds {
			if d.kind == class && d.name == name {
				s.within(f, f.splitName(name)).declare(f, d.node)
			}
		}
	}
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

// identity is a package or namespace as a thing with members, or the class
// that its parts declare.
func (s *space) identity() Identity {
	for _, p := range s.parts {
		if p.node.Kind() == syntax.Class && p.node.Attr(syntax.AttrForm) != "namespace" {
			return Identity{Outcome: Definite, Decl: p.node}
		}
	}
	return Identity{Outcome: Definite, Decl: s.parts[0].node, space: s}
}

// fullOf is the full name of a class or namespace that a file declares.
func (f *file) fullOf(n syntax.Node) []string {
	var out []string
	for ; n.Valid(); n = n.Parent() {
		switch n.Kind() {
		case syntax.Class:
			out = append(f.splitName(n.Name()), out...)
		case syntax.Module:
			out = append(f.packageName(), out...)
		}
	}
	return out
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
