package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Touches lists the bindings read, written and captured inside a node. A write
// to an item or a member of a variable counts as a write to the variable too.
// What the calls inside do in turn is not part of it.
func (p *Program) Touches(n syntax.Node) Touch {
	if !n.Valid() {
		return Touch{}
	}
	t := &touching{query: p.query(), root: n}
	t.out.Complete = true
	t.walk(n, n.Kind() == syntax.Lambda || n.Kind() == syntax.Function)
	return t.out
}

type touching struct {
	*query
	root syntax.Node
	out  Touch
}

// walk visits a part. later says that it belongs to a function, which runs at
// another time than the code around it.
func (t *touching) walk(n syntax.Node, later bool) {
	switch n.Kind() {
	case syntax.Opaque, syntax.Loss:
		t.out.Complete = t.out.Complete && n.Has(syntax.IsComplete)
	case syntax.Lambda, syntax.Function:
		later = true
	case syntax.Name, syntax.Pattern, syntax.Member:
		t.name(n, later)
	case syntax.Binding:
		if len(n.All(syntax.PartValues)) == 0 && !n.Has(syntax.IsDeclares) && !n.Has(syntax.IsRemoves) && n.Attr(syntax.AttrScope) != "" {
			return // it only says where a name lives
		}
	}
	for _, c := range n.Children() {
		t.walk(c, later)
	}
}

func (t *touching) name(n syntax.Node, later bool) {
	f := t.fileOf(n)
	up := n.Parent()
	if n.Kind() == syntax.Name && up.Valid() && up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
		return
	}
	if n.Kind() == syntax.Pattern && f.said[n] == nil {
		return
	}
	write, read := writes(n)
	b := t.identity(n).Binding
	if b == (Binding{}) {
		if write {
			t.out.Complete = false // it writes something, and nothing says what
		}
		return
	}
	if t.within(b.Scope) || !b.Scope.Valid() && !write { // nothing in the tree changes a name from outside it
		return
	}
	add := func(list *[]Binding) {
		if !slices.Contains(*list, b) {
			*list = append(*list, b)
		}
	}
	if read {
		add(&t.out.Reads)
	}
	if write {
		add(&t.out.Writes)
	}
	if later {
		add(&t.out.Captures)
	}
}

func (t *touching) within(scope syntax.Node) bool {
	for ; scope.Valid(); scope = scope.Parent() {
		if scope == t.root {
			return true
		}
	}
	return false
}

// writes reports how a name is used: as a target, or through an item or member
// that is one. A compound assignment also reads.
func writes(n syntax.Node) (write, read bool) {
	at := n
	inner := false
	for {
		up := at.Parent()
		if !up.Valid() {
			return false, true
		}
		switch up.Kind() {
		case syntax.Index, syntax.Member:
			if up.One(syntax.PartObject) != at {
				return false, true
			}
			inner = true
		case syntax.Pattern, syntax.Entry:
			if inner || up.One(syntax.PartKey) == at && up.Parent().Kind() != syntax.Loop {
				return false, true
			}
		case syntax.Binding:
			target := slices.Contains(up.All(syntax.PartTargets), at)
			return target, !target || inner || up.Attr(syntax.AttrOp) != ""
		case syntax.Loop, syntax.Handler, syntax.Parameter:
			target := up.One(syntax.PartTarget) == at
			return target, !target || inner
		case syntax.Arm:
			target := slices.Contains(up.All(syntax.PartPatterns), at)
			return target, !target
		case syntax.Conversion:
			target := up.One(syntax.PartPattern) == at
			return target, !target
		default:
			return false, true
		}
		at = up
	}
}
