package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// moduleTableWrites records which names a file's module-table writes (such as
// globals()[k] = v or globals().update(...)) may define. When any is true, a
// dynamic key, unknown mapping, or escaping table can define any name; runs
// marks dynamic code execution (such as exec).
type moduleTableWrites struct {
	keys map[string]bool
	runs bool
	any  bool
}

type tableWritesKey struct{ file *file }

func (w moduleTableWrites) mayWrite(name string) bool {
	return w.any || w.runs || w.keys[name]
}

func (w moduleTableWrites) writesKnown(name string) bool {
	return w.runs || w.keys[name]
}

func tableWrites(q *importing, f *file) moduleTableWrites {
	if !f.tables[f.root] {
		return moduleTableWrites{}
	}
	key := tableWritesKey{f}
	if got, ok := q.uses.Load(key); ok {
		return got.(moduleTableWrites)
	}
	low := q.low
	q.low = nobody
	out := scanTableWrites(q, f)
	closed := q.closed()
	q.low = min(low, q.low)
	if closed {
		got, _ := q.uses.LoadOrStore(key, out)
		return got.(moduleTableWrites)
	}
	return out
}

func scanTableWrites(q *importing, f *file) moduleTableWrites {
	out := moduleTableWrites{keys: map[string]bool{}}
	rule := f.rules.ScopeTable
	eval := evaluation{&query{asker: q.asker, kinship: q.naming.kinship, importing: q, reopening: q.naming.reopening, naming: q.naming}}
	constText := func(n syntax.Node) (string, bool) {
		if !n.Valid() {
			return "", false
		}
		before := q.relied.Len()
		c, ok := eval.constant(n, map[syntax.Node]bool{})
		q.relied.Truncate(before)
		if !ok || c.Items != nil || c.Literal.Form != "text" || !c.Literal.Complete || len(c.Assumed) > 0 {
			return "", false
		}
		return c.Literal.Value, true
	}
	var walk func(n, fn syntax.Node)
	walk = func(n, fn syntax.Node) {
		switch n.Kind() {
		case syntax.Opaque:
			if !n.Has(syntax.IsComplete) {
				out.runs = true
			}
			return
		case syntax.Function, syntax.Lambda, syntax.Class:
			fn = n
		case syntax.Call:
			name, given := lastName(n.One(syntax.PartCallee)), len(n.All(syntax.PartArguments))
			isFile := slices.Contains(rule.File, name) && given == 0
			isAround := slices.Contains(rule.Around, name) && given == 0 && fn == f.root
			isRuns := slices.Contains(rule.Runs, name) && given == 1 && fn == f.root
			switch {
			case isRuns:
				out.runs = true
				return
			case isFile || isAround:
				recordTableUse(n, constText, &out)
			}
		}
		for _, c := range n.Children() {
			walk(c, fn)
		}
	}
	walk(f.root, f.root)
	return out
}

func recordTableUse(n syntax.Node, constText func(syntax.Node) (string, bool), out *moduleTableWrites) {
	switch up := n.Parent(); up.Kind() {
	case syntax.OperatorNode:
		return
	case syntax.Index:
		if by, _ := target(up); !by.Valid() {
			return
		}
		keys := up.All(syntax.PartKeys)
		if len(keys) == 1 {
			if s, ok := constText(keys[0]); ok {
				out.keys[s] = true
				return
			}
		}
		out.any = true
	case syntax.Member:
		call := up.Parent()
		if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != up {
			out.any = true
			return
		}
		switch up.One(syntax.PartName).Name() {
		case "update":
			for _, a := range call.All(syntax.PartArguments) {
				switch {
				case a.Attr(syntax.AttrSpread) != "":
					out.any = true
				case a.Label() != "":
					out.keys[a.Label()] = true
				default:
					v := a.One(syntax.PartValue)
					if !v.Valid() || v.Kind() != syntax.Collection {
						out.any = true
						continue
					}
					for _, e := range v.All(syntax.PartEntries) {
						if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" {
							out.any = true
							break
						}
						if s, ok := constText(e.One(syntax.PartKey)); ok {
							out.keys[s] = true
						} else {
							out.any = true
							break
						}
					}
				}
			}
		case "setdefault":
			args := call.All(syntax.PartArguments)
			if len(args) >= 1 && args[0].Attr(syntax.AttrSpread) == "" && args[0].Label() == "" {
				if s, ok := constText(args[0].One(syntax.PartValue)); ok {
					out.keys[s] = true
					return
				}
			}
			out.any = true
		default:
			out.any = true
		}
	default:
		out.any = true
	}
}
