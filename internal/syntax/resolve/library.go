package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// indexLibraries follows module declarations from a manifest root. Multiple
// declarations can select the same file under opposite feature conditions.
func (p *Program) indexLibraries() {
	if len(p.paths.libraries) == 0 {
		return
	}
	m := p.modules
	m.library = map[*file]bool{}
	var queue []*file
	for _, name := range p.paths.libraries {
		if root := p.files[name]; root != nil && len(m.above[root]) == 0 {
			queue = append(queue, root)
		}
	}
	children := map[*file][]*file{}
	for child, decls := range m.above {
		parent := p.fileOf(decls[0])
		if all(decls, func(d syntax.Node) bool { return p.fileOf(d) == parent && stableModule(d) }) {
			children[parent] = append(children[parent], child)
		}
	}
	for i := 0; i < len(queue); i++ {
		f := queue[i]
		if m.library[f] || len(f.tree.Losses()) != 0 {
			continue
		}
		m.library[f] = true
		queue = append(queue, children[f]...)
	}
}

// LibraryMember asks whether a declaration in the test build also belongs to
// the library under the same feature and platform settings. The second result
// says whether module declarations determine ownership on this surface.
func (p *Program) LibraryMember(n syntax.Node) (member, modular bool) {
	if n.Tree().Surface().Rules.ImportPath.By != language.Module {
		return false, false
	}
	return p.modules.library[p.fileOf(n)] && stableModule(n), true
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
