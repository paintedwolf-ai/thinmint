package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// LibraryRole describes evidence from module declarations under fixed
// platform and feature settings. A shared source can serve several targets.
type LibraryRole uint8

const (
	NoLibraryPath LibraryRole = iota
	PossibleLibrary
	DefiniteLibrary
	NonModular
)

// indexLibraries follows each file once. A definite edge requires all
// declarations to agree on the parent independently of the test build.
// Otherwise even a single path from a library makes the file a candidate.
func (p *Program) indexLibraries() {
	if len(p.paths.libraries) == 0 {
		return
	}
	m := p.modules
	m.library = map[*file]LibraryRole{}
	type edge struct {
		file    *file
		certain bool
	}
	var queue []edge
	for _, name := range p.paths.libraries {
		if root := p.files[name]; root != nil {
			queue = append(queue, edge{root, len(m.above[root]) == 0})
		}
	}
	children := map[*file][]edge{}
	for child, decls := range m.above {
		parent := p.fileOf(decls[0])
		if all(decls, func(d syntax.Node) bool { return p.fileOf(d) == parent && stableModule(d) }) {
			children[parent] = append(children[parent], edge{child, true})
			continue
		}
		for _, d := range decls {
			parent := p.fileOf(d)
			withoutTests := builds{}
			for name := range parent.rules.BuildNames {
				withoutTests[name] = false
			}
			if !withoutTests.never(d) {
				children[parent] = append(children[parent], edge{child, false})
			}
		}
	}
	for i := 0; i < len(queue); i++ {
		e := queue[i]
		f := e.file
		if m.library[f] != NoLibraryPath {
			continue
		}
		m.library[f] = PossibleLibrary
		if e.certain && len(f.tree.Losses()) == 0 {
			m.library[f] = DefiniteLibrary
		}
		for _, child := range children[f] {
			child.certain = child.certain && m.library[f] == DefiniteLibrary
			queue = append(queue, child)
		}
	}
}

// LibraryMember asks whether a declaration also belongs to a library.
func (p *Program) LibraryMember(n syntax.Node) LibraryRole {
	if n.Tree().Surface().Rules.ImportPath.By != language.Module {
		return NonModular
	}
	role := p.modules.library[p.fileOf(n)]
	if role == DefiniteLibrary && !stableModule(n) {
		return PossibleLibrary
	}
	return role
}

func stableModule(n syntax.Node) bool {
	for at := n; at.Valid(); at = at.Parent() {
		switch at.Kind() {
		case syntax.Function:
			if at != n {
				return false
			}
		case syntax.Class:
			if at.Attr(syntax.AttrForm) != "namespace" {
				continue
			}
			for _, a := range at.All(syntax.PartAnnotations) {
				if a.Kind() != syntax.Annotation && dependsOnBuild(a) {
					return false
				}
			}
		case syntax.Arm:
			if at.Parent().Attr(syntax.AttrDecided) == "build" && dependsOnBuild(at.One(syntax.PartTest)) {
				return false
			}
		}
	}
	return true
}

func dependsOnBuild(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Name {
		return n.Tree().Surface().Rules.BuildNames[n.Name()]
	}
	return slices.ContainsFunc(n.Children(), dependsOnBuild)
}
