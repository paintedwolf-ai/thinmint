package lower

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The kinds of value that the walk itself looks at.
const (
	expressionKind = "expression"
	collectionKind = "collection"
	spreadKind     = "spread"
	pairKind       = "pair"
	functionKind   = "function"
)

// run evaluates a statement.
func (w *walker) run(n syntax.Node) *graph.Value {
	before := len(w.temps)
	v := w.eval(n)
	for _, s := range w.temps[before:] {
		w.now.env.set(s, nil)
	}
	w.temps = w.temps[:before]
	return v
}

// eval evaluates a node and returns its value, or nil if it has none.
func (w *walker) eval(n syntax.Node) *graph.Value {
	if !n.Valid() || w.exhausted() {
		return nil
	}
	var v *graph.Value
	if w.skipsSome(n) {
		v = w.optionalChain(n, func() *graph.Value { return w.node(n) })
	} else {
		v = w.node(n)
	}
	for _, u := range n.All(syntax.PartUnread) {
		w.opaque(u)
	}
	return v
}

// node has one function for each kind.
func (w *walker) node(n syntax.Node) *graph.Value {
	switch n.Kind() {
	case syntax.Block:
		return w.blockItems(n)
	case syntax.Binding:
		return w.binding(n)
	case syntax.Branch:
		return w.branch(n)
	case syntax.Loop:
		return w.loop(n)
	case syntax.Exit:
		return w.exit(n)
	case syntax.Try:
		return w.try(n)
	case syntax.Resource:
		return w.resource(n, n.All(syntax.PartItems))
	case syntax.Defer:
		return w.deferUntilEnd(n)
	case syntax.Yield:
		return w.yield(n)
	case syntax.Lambda:
		return w.lambda(n)
	case syntax.Function:
		return w.nested(n)
	case syntax.Call:
		return w.call(n)
	case syntax.Spawn:
		return w.spawn(n)
	case syntax.Await:
		return w.await(n)
	case syntax.Opaque, syntax.Loss:
		return w.opaque(n)
	}
	return w.simple(n)
}

// simple reads the kinds that only make a value.
func (w *walker) simple(n syntax.Node) *graph.Value {
	switch n.Kind() {
	case syntax.Argument, syntax.Entry:
		return w.eval(n.One(syntax.PartValue))
	case syntax.Name:
		return w.read(n)
	case syntax.Literal:
		return w.literal(n, n.Literal())
	case syntax.Template:
		return w.derived(n, "template", w.all(n.All(syntax.PartParts))...)
	case syntax.Collection:
		return w.collection(n)
	case syntax.Member:
		return w.member(n)
	case syntax.Index:
		return w.index(n)
	case syntax.OperatorNode:
		return w.operator(n)
	case syntax.Conversion:
		return w.conversion(n)
	case syntax.Range:
		return w.derived(n, "interval", w.all([]syntax.Node{n.One(syntax.PartFrom), n.One(syntax.PartTo), n.One(syntax.PartStep)})...)
	case syntax.Comprehension:
		return w.comprehension(n)
	case syntax.Type:
		return w.made(n, "type")
	}
	return nil // a declaration, which does nothing where it stands
}

// blockItems runs the items of a block. Its value is that of the last one.
func (w *walker) blockItems(n syntax.Node) *graph.Value {
	var last *graph.Value
	items := n.All(syntax.PartItems)
	run := func() {
		for _, i := range items {
			w.record(w.span(i))
			last = w.run(i)
		}
	}
	defers := slices.ContainsFunc(items, func(i syntax.Node) bool {
		return i.Kind() == syntax.Defer && i.Attr(syntax.AttrUntil) == "block"
	})
	if n.Label() == "" && !defers {
		run()
		return last
	}
	base := w.fork()
	to := &target{node: n, frame: w.frame}
	outer := w.block
	w.block = to
	w.targets = append(w.targets, to)
	left := w.exits(func() {
		out := w.watch(n, run)
		w.cleanup(base, out, func() { w.runDeferred(to) })
	})
	w.targets = w.targets[:len(w.targets)-1]
	w.block = outer
	w.take(base, left, func(l *leaving) bool { return l.to == to })
	return last
}

// made is a value of the source without inputs.
func (w *walker) made(n syntax.Node, kind string) *graph.Value {
	return w.keep(&graph.Value{Span: w.span(n), Kind: kind, Raw: w.text(n)})
}

func (w *walker) text(n syntax.Node) string { return n.Tree().Source(n.Span()) }

// derived is a value that depends on others. A part without a value is left out.
func (w *walker) derived(n syntax.Node, kind string, from ...*graph.Value) *graph.Value {
	v := w.made(n, kind)
	v.Args = slices.DeleteFunc(from, func(x *graph.Value) bool { return x == nil })
	v.Deps = slices.Clone(v.Args)
	return v
}

func (w *walker) expression(at syntax.Node, name string, args ...*graph.Value) *graph.Value {
	v := w.derived(at, expressionKind, args...)
	v.Name = name
	return v
}

func (w *walker) all(nodes []syntax.Node) []*graph.Value {
	var out []*graph.Value
	for _, n := range nodes {
		if v := w.eval(n); v != nil {
			out = append(out, v)
		}
	}
	return out
}

// literal makes the value of a literal. The facts write a text in quotes.
func (w *walker) literal(n syntax.Node, l syntax.LiteralValue) *graph.Value {
	v := w.made(n, l.Form)
	v.Type = l.Form
	if !l.Complete {
		v.Unknown = true
		return v
	}
	v.Raw = l.Value
	switch l.Form {
	case "text":
		v.Raw = `"` + l.Value + `"`
	case "null":
		v.Raw = "null"
	}
	w.about[v] = about{literal: &l}
	return v
}

func (w *walker) null(at syntax.Node) *graph.Value {
	return w.literal(at, syntax.LiteralValue{Form: "null", Complete: true})
}

// read gives what a name holds. A name that the walk has not seen written keeps
// one value, so that two reads of it agree.
func (w *walker) read(n syntax.Node) *graph.Value {
	id := w.Identity(n)
	if id.Binding == (resolve.Binding{}) {
		v := w.made(n, "id")
		w.declared(v, id, nil)
		return v
	}
	s := w.slotOf(id.Binding)
	if v := w.now.env.get(s); v != nil {
		return v
	}
	v := w.first(n, id)
	w.put(w.now.env, s, v)
	return v
}

// first is the value of a variable that nothing on these paths has written.
func (w *walker) first(n syntax.Node, id resolve.Identity) *graph.Value {
	if c, ok := w.Constant(n); ok && c.Literal.Complete {
		return w.literal(n, c.Literal)
	}
	v := w.made(n, "id")
	w.declared(v, id, nil)
	return v
}

// declared notes that a value is a function or class of the project.
func (w *walker) declared(v *graph.Value, id resolve.Identity, self *graph.Value) {
	if id.Outcome != resolve.Definite {
		return
	}
	switch id.Decl.Kind() {
	case syntax.Function:
		v.AlwaysTruthy = true
		w.about[v] = about{runs: &closure{node: id.Decl, up: w.frameAround(id.Decl), self: self}}
	case syntax.Class:
		v.AlwaysTruthy = true
		w.about[v] = about{class: id.Decl}
	}
}

func (w *walker) collection(n syntax.Node) *graph.Value {
	var parts []*graph.Value
	for _, e := range n.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry {
			parts = append(parts, w.eval(e))
			continue
		}
		value := w.eval(e.One(syntax.PartValue))
		if e.Attr(syntax.AttrSpread) != "" {
			value = w.derived(e, spreadKind, value)
		}
		if key := e.One(syntax.PartKey); key.Valid() && value != nil {
			value = w.pair(e, key, value)
		}
		parts = append(parts, value)
	}
	v := w.derived(n, collectionKind, parts...)
	v.Type = collectionKind
	return v
}

// pair is an entry with a key. A name as a key names a field.
func (w *walker) pair(e, key syntax.Node, value *graph.Value) *graph.Value {
	if key.Kind() == syntax.Name {
		v := w.derived(e, pairKind, value)
		v.Name = key.Name()
		return v
	}
	k := w.eval(key)
	v := w.derived(e, pairKind, k, value)
	if l := w.about[k].literal; l != nil && l.Complete {
		v.Name = l.Value
	}
	return v
}

func (w *walker) member(n syntax.Node) *graph.Value {
	object := n.One(syntax.PartObject)
	if !object.Valid() {
		return w.made(n, "id")
	}
	o := w.eval(object)
	if o == nil {
		return nil
	}
	w.skipsNull(n, o)
	return w.memberOf(n, o, n.One(syntax.PartName).Name())
}

// memberOf reads a member of an object, or what was last written to it.
func (w *walker) memberOf(n syntax.Node, object *graph.Value, name string) *graph.Value {
	s := w.memberSlot(object, name)
	if v := w.now.env.get(s); v != nil {
		return v
	}
	if object.Kind == collectionKind {
		for _, p := range object.Args {
			if p.Kind == pairKind && p.Name == name {
				return p.Args[len(p.Args)-1]
			}
		}
	}
	w.fails("null_member", n)
	w.fails("member", n)
	v := w.derived(n, "member", object)
	v.Name = name
	if n.Kind() == syntax.Member {
		w.declared(v, w.memberIdentity(n, object), object)
	}
	w.put(w.now.env, s, v)
	return v
}

func (w *walker) index(n syntax.Node) *graph.Value {
	object := w.eval(n.One(syntax.PartObject))
	if object == nil {
		return nil
	}
	w.skipsNull(n, object)
	keys := w.all(n.All(syntax.PartKeys))
	name, ok := w.keyName(keys)
	if ok {
		if v := w.now.env.get(w.memberSlot(object, name)); v != nil {
			return v
		}
		if v := w.entryOf(object, *w.about[keys[0]].literal); v != nil {
			return v
		}
	}
	w.fails("index", n)
	w.fails("key", n)
	v := w.derived(n, "member", append([]*graph.Value{object}, keys...)...)
	if ok {
		w.put(w.now.env, w.memberSlot(object, name), v)
	}
	return v
}

// keyName names the slot of an element whose key is a literal.
func (w *walker) keyName(keys []*graph.Value) (string, bool) {
	if len(keys) != 1 {
		return "", false
	}
	l := w.about[keys[0]].literal
	if l == nil || !l.Complete {
		return "", false
	}
	return "[" + l.Form + " " + l.Value + "]", true
}

// entryOf finds the element of a literal collection. Without keys in the source
// the position is the key.
func (w *walker) entryOf(object *graph.Value, key syntax.LiteralValue) *graph.Value {
	if object.Kind != collectionKind {
		return nil
	}
	for i, p := range object.Args {
		switch {
		case p.Kind == spreadKind:
			return nil
		case p.Kind == pairKind:
			if l := w.about[p.Args[0]].literal; len(p.Args) == 2 && l != nil && *l == key {
				return p.Args[1]
			}
		case key.Form == "number" && key.Value == strconv.Itoa(i):
			return p
		}
	}
	return nil
}

func (w *walker) comprehension(n syntax.Node) *graph.Value {
	base, result := w.fork(), w.temporary()
	var over *graph.Value
	none := flow{slices.Clone(w.now.paths), base.push()}
	w.sometimes(func() {
		for _, c := range n.All(syntax.PartClauses) {
			if c.Kind() != syntax.Loop {
				w.eval(c)
				continue
			}
			over = w.eval(c.One(syntax.PartOver))
			if t := c.One(syntax.PartTarget); t.Valid() {
				w.bind(t, w.derived(c, "member", over))
			}
		}
		w.set(result, w.eval(n.One(syntax.PartEntry)))
	})
	each := w.now.env.get(result)
	w.now = w.join(base, none, w.now)
	return w.derived(n, "comprehension", over, each)
}

func (w *walker) conversion(n syntax.Node) *graph.Value {
	value := w.eval(n.One(syntax.PartValue))
	if value == nil {
		return nil
	}
	switch n.Attr(syntax.AttrForm) {
	case "test":
		if p := n.One(syntax.PartPattern); p.Valid() {
			v := w.matches(p, value)
			w.bind(p, value)
			return v
		}
		return w.expression(n, "is", value, w.eval(n.One(syntax.PartType)))
	case "present":
		w.fails("present", n)
		return value
	case "checked":
		w.fails("convert", n)
		return value
	}
	return w.derived(n, "conversion", value)
}
