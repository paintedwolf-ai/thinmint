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
	// A possible method call can leave the result expression known even
	// when its effects and completion are uncertain.
	read := op.Pure || s.open && len(c.standing.begun) == 0 && len(s.writes) == 0 && len(s.changes) == 0
	last, ok := straight(fn.node, !read)
	if !ok {
		return
	}
	var value *graph.Value
	if read {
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
	c.recordReturn(op, value)
	if op.Pure && !op.Unknown && !value.Unknown && !value.Killed {
		held := c.about[value]
		if held.owner != nil {
			known := c.about[v]
			known.owner = held.owner
			c.about[v] = known
		}
		// A freestanding module function needs no frame or receiver from the factory.
		if target := held.runs; target != nil && target.self == nil && target.node.Kind() == syntax.Function &&
			target.node.Parent() == target.node.Tree().Root() && !target.node.One(syntax.PartReceiver).Valid() {
			known := c.about[v]
			known.runs = target
			c.about[v] = known
		}
	}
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
	op.Outputs = []*graph.Output{c.output(v, value)}
	c.addDeps(v, value)
	if !value.Unknown {
		inheritResultType(v, value)
	}
	if !op.Total && !s.open {
		var numeric bool
		op.Total, numeric = c.computes(value)
		if numeric && v.NumberKind == graph.UnknownNumber {
			v.NumberKind = graph.DefaultNumber
		}
	}
}

// A concrete numeric result can narrow a declaration that also permits booleans.
func inheritResultType(v, result *graph.Value) {
	if v.Type == "" || v.NumberMayBeBool && result.Type == graph.NumberType && !result.Unknown {
		v.Type, v.NumberMayBeBool = result.Type, result.NumberMayBeBool
	}
}

// output says which arguments a result depends on, and whether it is one of
// them.
func (c call) output(v, value *graph.Value) *graph.Output {
	out := &graph.Output{Span: value.Span, Result: v, Complete: !value.Unknown}
	if !out.Complete {
		return out
	}
	var inputs []*graph.Value
	for _, a := range c.values() {
		if a == value {
			out.Identity = a
		} else if inputs == nil {
			var walk sourceWalk
			inputs = walk.sources([]*graph.Value{value})
		}
		if a == value || slices.Contains(inputs, a) {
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
	} else if body.Has(syntax.DiscardsTail) {
		return syntax.Node{}, false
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
	lost, seen := c.test.ParseLoss(), c.seenDamage
	c.seenDamage = nil
	defer func() { c.seenDamage = seen }()
	c.now = flow{slices.Clone(now.paths), now.env.push()}
	c.out, c.region, c.place, c.watched = nil, &graph.Region{}, place{frame: f}, 0
	if !c.pass(fn) {
		c.now, c.out, c.region, c.place, c.watched, c.replaced = now, out, region, where, watched, replaced
		c.test.Operations = c.test.Operations[:operations]
		c.test.TruncateUnknowns(unknowns, lost)
		return nil
	}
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
	c.test.Operations = c.test.Operations[:operations]
	// Only the walk's own stop survives the speculative evaluation.
	extra := c.test.Unknowns[unknowns:]
	c.test.TruncateUnknowns(unknowns, lost)
	for _, u := range extra {
		if u.Extent == graph.DeclarationExtent && graph.StopsReading(u.Reason) {
			c.test.Record(u)
		}
	}
	c.now, c.out, c.region, c.place, c.watched, c.replaced = now, out, region, where, watched, replaced
	return v
}

// computes says that a value follows from literals of one kind by arithmetic or
// a comparison, which no code of the project takes part in.
func (w *knowledge) computes(v *graph.Value) (total, numericDefault bool) {
	type domain uint8
	const (
		unknown domain = iota
		number
		defaultNumber
		text
		comparison
	)
	form := ""
	seen := map[*graph.Value]domain{}
	var result func(*graph.Value) domain
	result = func(v *graph.Value) domain {
		if d, ok := seen[v]; ok {
			return d
		}
		seen[v] = unknown
		if l := w.about[v].literal; l != nil {
			if !l.Complete || form != "" && form != l.Form {
				return unknown
			}
			form = l.Form
			switch {
			case form == "text":
				seen[v] = text
			case form == "number" && l.Number == "":
				seen[v] = defaultNumber
			case form == "number":
				seen[v] = number
			}
			return seen[v]
		}
		if v.Kind != expressionKind || len(v.Args) != 2 {
			return unknown
		}
		a, b := result(v.Args[0]), result(v.Args[1])
		if a == unknown || b == unknown {
			return unknown
		}
		switch v.Name {
		case "==", "!=":
			seen[v] = comparison
		case "+", "-", "*":
			// Only arithmetic requires compatible numeric domains.
			if a == b && (a == number || a == defaultNumber || a == text && v.Name == "+") {
				seen[v] = a
			}
		}
		return seen[v]
	}
	d := result(v)
	return d != unknown, d == defaultNumber
}
