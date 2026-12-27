package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// seedMethods seeds ordinary member slots without executing a module initializer.
// A fixed name alone does not establish the current contents of its object.
func seedMethods(w *state, object *graph.Value, name syntax.Node) {
	b := name.Parent()
	if w.frame == nil || w.rules.MemberKeys != language.Yes || !b.Valid() || b.Kind() != syntax.Binding || !b.Has(syntax.IsConstant) {
		return
	}
	value := b.One(syntax.PartValues)
	if !value.Valid() || value.Kind() != syntax.Collection || len(b.All(syntax.PartTargets)) != 1 {
		return
	}
	entry := value.One(syntax.PartEntries)
	if !entry.Valid() || !methodEntry(entry) {
		return
	}
	calls, kept, _ := w.Kept(name)
	if !kept || len(calls) == 0 {
		return
	}
	for _, at := range calls {
		w.cost.Work++
		if w.overBudget() || functionAround(at) != w.frame.function {
			return
		}
	}
	entries := value.All(syntax.PartEntries)
	methods := methodSet{}
	for _, entry := range entries {
		key, fn := entry.One(syntax.PartKey), entry.One(syntax.PartValue)
		if !key.Valid() || key.Kind() != syntax.Literal || !methodEntry(entry) {
			return
		}
		lit := key.Literal().AsKey(w.rules.MemberKeys)
		if !lit.Complete || methods[lit.Value].Valid() || !independentMethod(w, fn) {
			return
		}
		methods[lit.Value] = fn
	}
	if !methods.accounted(w, name, calls) {
		return
	}
	for _, entry := range entries {
		key := entry.One(syntax.PartKey).Literal().AsKey(w.rules.MemberKeys).Value
		fn := methods[key]
		v := w.made(fn, functionKind)
		w.declared(v, resolve.Identity{Outcome: resolve.Definite, Decl: fn}, nil)
		w.discover(w.memberSlot(object, key), v)
	}
}

type methodSet map[string]syntax.Node

// accounted accepts only calls of a declared method or a known replacement.
func (methods methodSet) accounted(w *state, name syntax.Node, calls []syntax.Node) bool {
	for _, at := range calls {
		callee := at.One(syntax.PartCallee)
		if callee.Valid() && callee.Kind() == syntax.Member && methods[callee.One(syntax.PartName).Name()].Valid() &&
			w.Identity(callee.One(syntax.PartObject)).Decl == name {
			// A method can hand the receiver back through a second use
			// as an argument, even if the body never reads its receiver.
			for _, arg := range at.All(syntax.PartArguments) {
				w.cost.Work++
				c, known := w.Constant(arg.One(syntax.PartValue))
				if !known || !c.Literal.Complete || arg.Attr(syntax.AttrSpread) != "" || w.overBudget() {
					return false
				}
			}
			continue
		}
		e, ok := w.asRow(at)
		if !ok || len(e.Steps) != 1 || len(e.Gaps) != 0 || !e.Steps[0].Replaces.Object.Valid() ||
			w.Identity(e.Steps[0].Replaces.Object).Decl != name {
			return false
		}
	}
	return true
}

func methodEntry(entry syntax.Node) bool {
	fn := entry.One(syntax.PartValue)
	return fn.Valid() && fn.Kind() == syntax.Function && fn.Has(syntax.IsOwnSelf) &&
		!fn.One(syntax.PartGetter).Valid() && !fn.One(syntax.PartSetter).Valid()
}

// A method can change or expose its receiver, including through a closure.
func independentMethod(w *state, n syntax.Node) bool {
	w.cost.Work++
	if w.overBudget() || n.Kind() == syntax.Call || n.Kind() == syntax.Opaque || n.Kind() == syntax.Binding ||
		n.Kind() == syntax.Name && (slices.Contains(w.rules.MemberSelf.Names, n.Name()) || slices.Contains(w.rules.MemberSelf.Base, n.Name())) {
		return false
	}
	for _, child := range n.Children() {
		if !independentMethod(w, child) {
			return false
		}
	}
	return true
}
