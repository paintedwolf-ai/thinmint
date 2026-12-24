package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// returns notes what a call gives back, in terms of its arguments. That can be
// said of a function that does nothing else: it binds its own variables and
// returns once, at its end.
func (c call) returns(v *graph.Value, fn *closure, s *summary) {
	op := v.Origin
	if s.acts != no || s.throws || s.defers || s.generates {
		return
	}
	last, ok := straight(fn.node, !op.Pure)
	if !ok {
		if op.Pure && !s.open && !s.hides {
			c.branchReturns(v, fn.node)
		}
		return
	}
	var value *graph.Value
	if op.Pure {
		value = c.aside(fn, last)
	} else if last.Kind() == syntax.Literal {
		value = c.eval(last) // whatever the function wrote before
	}
	if value == nil {
		return
	}
	if value.Kind == collectionKind && value.Name == "tuple" && len(op.ResultTypes) > 1 {
		if len(value.Args) != len(op.ResultTypes) {
			return
		}
		value = value.Args[0] // the call stands for the first of its results
	}
	op.Returned = value
	if value.Kind == collectionKind || c.about[value].sized != nil {
		least, most := c.size(value)
		known := c.about[v]
		known.sized = &extents{least, most}
		c.about[v] = known
	} else if value.Kind == "null" && len(op.ResultTypes) > 0 && slices.Contains(c.rules.ValueEmptyNull, op.ResultTypes[0]) {
		known := c.about[v]
		known.sized = &extents{0, 0}
		c.about[v] = known
	}
	op.Summary.Outputs = []*graph.Output{c.output(v, value)}
	c.addDeps(v, value)
	if v.Type == "" && !value.Unknown {
		v.Type = value.Type
	}
	op.Total = op.Total || c.computes(value)
}

// branchReturns infers a uniform concrete type (and collection size bounds) when
// every control-flow path through a pure, closed branched function ends in a
// plain literal or collection return of the same type.
func (c call) branchReturns(v *graph.Value, fn syntax.Node) {
	body := fn.One(syntax.PartBody)
	if !body.Valid() || body.Kind() != syntax.Block || body.Label() != "" {
		return
	}
	var rets []syntax.Node
	var walkBlock func(syntax.Node) (alwaysReturns bool, ok bool)
	walkBlock = func(blk syntax.Node) (bool, bool) {
		items := []syntax.Node{blk}
		if blk.Kind() == syntax.Block {
			if blk.Label() != "" {
				return false, false
			}
			items = blk.All(syntax.PartItems)
		}
		for _, item := range items {
			switch item.Kind() {
			case syntax.Exit:
				if item.Attr(syntax.AttrForm) != byReturn {
					return false, false
				}
				val := item.One(syntax.PartValue)
				if !val.Valid() || !plain(val) {
					return false, false
				}
				rets = append(rets, val)
				return true, true
			case syntax.Branch:
				arms := item.All(syntax.PartArms)
				if len(arms) == 0 {
					return false, false
				}
				allReturn, hasElse := true, false
				for _, arm := range arms {
					if !arm.One(syntax.PartTest).Valid() {
						hasElse = true
					}
					armBody := arm.One(syntax.PartBody)
					if !armBody.Valid() {
						allReturn = false
						continue
					}
					ret, ok := walkBlock(armBody)
					if !ok {
						return false, false
					}
					if !ret {
						allReturn = false
					}
				}
				if hasElse && allReturn {
					return true, true
				}
			case syntax.Binding:
				if !plain(item) {
					return false, false
				}
			default:
				if !plain(item) {
					return false, false
				}
			}
		}
		return false, true
	}
	always, ok := walkBlock(body)
	if !ok || !always || len(rets) == 0 {
		return
	}
	common := ""
	minSize, maxSize := -1, -1
	sized := true
	for _, r := range rets {
		typ := ""
		switch r.Kind() {
		case syntax.Collection:
			typ = collectionKind
			elems := r.All(syntax.PartItems)
			if slices.ContainsFunc(elems, func(e syntax.Node) bool { return e.Kind() == syntax.Spread }) {
				sized = false
			} else {
				n := len(elems)
				if minSize < 0 || n < minSize {
					minSize = n
				}
				if n > maxSize {
					maxSize = n
				}
			}
		case syntax.Literal:
			lit := r.Literal()
			if !lit.Complete || lit.Form == "" || lit.Form == "null" {
				return
			}
			typ = lit.Form
		default:
			return
		}
		if common == "" {
			common = typ
		} else if common != typ {
			return
		}
	}
	if v.Type == "" {
		v.Type = common
	}
	if common == collectionKind && sized && minSize >= 0 {
		known := c.about[v]
		known.sized = &extents{minSize, maxSize}
		if minSize == 0 {
			known.anySize = true
		}
		c.about[v] = known
	}
}

// output says which arguments a result depends on, and whether it is one of
// them.
func (c call) output(v, value *graph.Value) *graph.Output {
	out := &graph.Output{Span: value.Span, Result: v, Complete: !value.Unknown}
	for _, a := range c.values() {
		if a == value {
			out.Identity = a
		}
		if a == value || slices.Contains(sources(value), a) {
			out.Inputs = append(out.Inputs, a)
		}
	}
	return out
}

// straight gives the expression that a function returns if no other way leads
// through it. Before that it only sets variables, or also what is in a value if
// it writes.
func straight(fn syntax.Node, writes bool) (last syntax.Node, ok bool) {
	body := fn.One(syntax.PartBody)
	if !body.Valid() || body.Kind() == syntax.Block && (body.Label() != "" || len(body.All(syntax.PartItems)) == 0) {
		return last, false
	}
	items := []syntax.Node{body}
	if body.Kind() == syntax.Block {
		items = body.All(syntax.PartItems)
	}
	last = items[len(items)-1]
	if last.Kind() == syntax.Exit && last.Attr(syntax.AttrForm) == byReturn {
		last = last.One(syntax.PartValue)
	}
	for _, i := range items[:len(items)-1] {
		if i.Kind() != syntax.Binding || !writes && slices.ContainsFunc(i.All(syntax.PartTargets), func(t syntax.Node) bool { return t.Kind() != syntax.Name }) || !plain(i) {
			return last, false
		}
	}
	return last, last.Valid() && plain(last)
}

// plain says that a node only computes a value, and always in the same way.
func plain(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Comprehension:
		clauses := n.All(syntax.PartClauses)
		if len(clauses) != 1 || clauses[0].Kind() != syntax.Loop || clauses[0].One(syntax.PartTest).Valid() {
			return false
		}
		return plain(clauses[0].One(syntax.PartOver)) && plain(n.One(syntax.PartEntry))
	case syntax.Branch, syntax.Loop, syntax.Exit, syntax.Try, syntax.Resource, syntax.Defer, syntax.Yield, syntax.Lambda, syntax.Function,
		syntax.Class, syntax.Await, syntax.Spawn, syntax.Block, syntax.Opaque, syntax.Loss:
		return false
	}
	return !slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return !plain(c) })
}

// aside evaluates the body of a function without a trace in the test: neither
// the calls inside nor how they can end belong to what the test does.
func (c call) aside(fn *closure, last syntax.Node) *graph.Value {
	f := &frame{function: fn.node, up: fn.up, caller: c.frame, self: fn.self, site: c.frame.site, depth: c.frame.depth + 1}
	if reason, _ := c.refuses(f); reason != "" {
		return nil
	}
	c.frames++
	now, out, region, where, watched, replaced := c.now, c.out, c.region, c.place, c.watched, c.replaced
	operations, unknowns := len(c.test.Operations), len(c.test.Unknowns)
	c.now = flow{slices.Clone(now.paths), now.env.push()}
	c.out, c.region, c.place, c.watched = nil, &graph.Region{}, place{frame: f}, 0
	c.pass(fn)
	if body := fn.node.One(syntax.PartBody); body.Kind() == syntax.Block {
		items := body.All(syntax.PartItems)
		for _, i := range items[:len(items)-1] {
			c.eval(i)
		}
	}
	v := c.eval(last)
	if last.Parent().Kind() != syntax.Exit {
		v = c.ending(fn.node, v)
	}
	if !c.now.live() || len(c.test.Unknowns) > unknowns {
		v = nil
	}
	c.test.Operations, c.test.Unknowns = c.test.Operations[:operations], c.test.Unknowns[:unknowns]
	c.now, c.out, c.region, c.place, c.watched, c.replaced = now, out, region, where, watched, replaced
	return v
}

// computes says that a value follows from literals of one kind by arithmetic or
// a comparison, which no code of the project takes part in.
func (w *knowledge) computes(v *graph.Value) bool {
	form, products, seen := "", false, map[*graph.Value]bool{}
	var only func(*graph.Value) bool
	only = func(v *graph.Value) bool {
		if seen[v] {
			return true // or the answer is no already
		}
		seen[v] = true
		if l := w.about[v].literal; l != nil {
			same := form == "" || form == l.Form
			form = l.Form
			return same && l.Complete && (l.Form == "number" || l.Form == "text")
		}
		if v.Kind != expressionKind || len(v.Args) == 0 || !slices.Contains([]string{"+", "-", "*", "==", "!="}, v.Name) {
			return false
		}
		products = products || v.Name == "-" || v.Name == "*"
		return !slices.ContainsFunc(v.Args, func(a *graph.Value) bool { return !only(a) })
	}
	return only(v) && (form == "number" || !products)
}
