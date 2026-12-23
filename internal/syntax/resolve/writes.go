package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// outsideWrites lists the assignments that reach a name of a file or class
// through that file or class, as module.name = value does.
func (q *query) outsideWrites(home syntax.Node, name string) []*decl {
	if home.Kind() == syntax.Module && q.fileOf(home).rules.ImportPath.By == language.Relative {
		return nil // only what the file exports is replaced
	}
	return slices.DeleteFunc(slices.Clone(q.members[name]), func(w *decl) bool {
		id := q.identity(w.said.One(syntax.PartObject))
		if id.Outcome != Definite || !id.names() {
			return true
		}
		if id.space != nil && home.Kind() == syntax.Module {
			return !slices.ContainsFunc(id.space.parts, func(p part) bool { return p.node == home })
		}
		return id.Decl != home
	})
}

// rewrites lists the places that give a member another value: on the module or
// class it belongs to, or on the variable that a node reads it from.
func (q *query) rewrites(n, object syntax.Node, of Identity, name string) []syntax.Node {
	var out []syntax.Node
	for _, w := range q.members[name] {
		on := w.said.One(syntax.PartObject)
		if w.said == n || !on.Valid() || of.Outcome == Definite && of.Decl.Kind() == syntax.Module && q.fileOf(of.Decl).gives(w) {
			continue
		}
		id, hit := q.identity(on), false
		switch {
		case !id.names():
			hit = id.Binding.Name != "" && id.Binding == q.identity(object).Binding
		case id.Outcome == External || of.Outcome == External:
			hit = id.same(of)
		case of.Outcome == Definite && of.Decl.Kind() == syntax.Class:
			hit = slices.ContainsFunc(q.lineage(of.Decl), func(s step) bool {
				return slices.ContainsFunc(s.parts, func(p part) bool { return p.node == id.Decl })
			})
		case of.Outcome == Definite:
			hit = id.Decl == of.Decl
		}
		if hit {
			out = append(out, w.said)
		}
	}
	return out
}

func (id Identity) rewritten(at []syntax.Node) Identity {
	for _, n := range at {
		if !slices.Contains(id.Writes, n) {
			id.Writes = append(slices.Clone(id.Writes), n)
		}
	}
	return id
}

func saidBy(ds []*decl) []syntax.Node {
	var out []syntax.Node
	for _, d := range ds {
		out = append(out, d.said)
	}
	return out
}

// addressed reports whether a pointer to a variable is taken, through which
// anything could give it another value.
func (q *query) addressed(d *decl) bool {
	return slices.ContainsFunc(q.words()[d.name], func(n syntax.Node) bool {
		at := n
		for up := at.Parent(); up.Valid() && (up.Kind() == syntax.Member || up.Kind() == syntax.Index); up = up.Parent() {
			at = up
		}
		up := at.Parent()
		if !up.Valid() || up.Kind() != syntax.OperatorNode || !slices.Contains(up.Ops(), syntax.OpAddress) {
			return false
		}
		if member := n.Parent(); member.Kind() == syntax.Member && member.One(syntax.PartName) == n {
			return d.home.Kind() == syntax.Module || d.home.Kind() == syntax.Class
		}
		f, own := q.fileOf(n), q.fileOf(d.node)
		return (f == own || d.home.Kind() == syntax.Module && f.sees(own)) && finds(f, n, d)
	})
}
