package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

func (f *file) extendsMacros(n syntax.Node) bool {
	extends := func(v syntax.Node) bool {
		return v.Kind() == syntax.Name && v.Name() == f.rules.ImportPath.MacroUse
	}
	for _, a := range n.All(syntax.PartAnnotations) {
		if hasAnnotation(a, extends) {
			return true
		}
	}
	return false
}

// textualShadow asks whether a textual macro may displace the ordinary
// lookup. A child sees the parent at its declaration, even across files.
// A module extending its scope contributes only what is visible at its end.
func (q *naming) textualShadow(a asking, id Identity) bool {
	type site struct {
		at  syntax.Node
		end bool
	}
	seen := map[site]bool{}
	todo := []site{{at: a.at}}
	for i := 0; i < len(todo); i++ {
		next := todo[i]
		if seen[next] {
			continue
		}
		seen[next] = true
		f := q.fileOf(next.at)
		scope, before := next.at.Parent(), next.at.Span().Start
		if next.end {
			scope, before = next.at, next.at.Span().End
		}
		for ; scope.Valid(); scope = scope.Parent() {
			ds := f.scopeOf(scope).named(a.name)
			modules := q.modules.extends[scope]
			var parents []syntax.Node
			if scope == f.root && !next.end {
				parents = q.modules.above[f]
			}
			// Charge before enqueuing even if several paths share a file.
			cost := 1 + len(ds) + len(modules) + len(parents)
			if cost > longest-q.steps {
				q.exceeded()
				return true
			}
			q.count(cost)
			var local, visible bool
			for _, d := range ds {
				if d.macro && d.from.Span().End <= before {
					local = local || d.node() == id.Decl && next.at == a.at
					visible = true
				}
			}
			if visible && !local {
				return true
			}
			for _, n := range modules {
				if n.Span().End > before || local && n.Span().End <= id.Decl.Span().Start {
					continue
				}
				target := q.module(n).Decl
				if !target.Valid() { // the missing module could supply any name
					return true
				}
				todo = append(todo, site{target, true})
			}
			if local || next.end {
				break
			}
			for _, parent := range parents {
				todo = append(todo, site{at: parent})
			}
		}
	}
	return false
}
