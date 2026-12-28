package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// origin is where a local variable gets a value from. inside says that it gets
// a part of it.
type origin struct {
	node   syntax.Node
	inside bool
}

// A whole-object change includes its contents for arguments and receivers.
// A variable can lose its binding, so keep writes through its members distinct.
func (b *summarizer) mark(c changing) {
	c.at, c.maybe = b.at, c.maybe || b.unsure
	whole := c
	whole.inside = false
	for i, o := range b.out.changes {
		if o.same(c) || c.of != aVariable && o.same(whole) {
			if o.maybe && !c.maybe {
				b.out.changes[i] = c
			}
			return
		}
	}
	b.out.changes = append(b.out.changes, c)
}

// possibly runs something that marks what may change, but need not.
func (b *summarizer) possibly(run func()) {
	was := b.unsure
	b.unsure = true
	run()
	b.unsure = was
}

// target notes what an assignment changes, apart from the variable it sets.
func (b *summarizer) target(t, in syntax.Node) {
	switch t.Kind() {
	case syntax.Member, syntax.Index:
		b.roots(t.One(syntax.PartObject), false)
	case syntax.OperatorNode:
		b.roots(t.All(syntax.PartOperands)[0], false)
	case syntax.Pattern, syntax.Entry, syntax.Collection:
		for _, c := range t.Children() {
			b.target(c, in)
		}
	case syntax.Name:
		name := b.Identity(t).Binding
		switch {
		case name == (resolve.Binding{}):
			b.unclear() // it writes something, and nothing says what
		case name.Scope.Valid() && name.Scope.Kind() == syntax.Class:
			b.mark(changing{of: itself}) // a member that is named without its object
			return
		}
		if op := in.Attr(syntax.AttrOp); op != "" && slices.Contains(b.rules.OperatorUser, op) {
			b.roots(t, false) // the type can change the object in place
		}
	case syntax.Type, syntax.Literal:
	default:
		b.roots(t, false)
	}
}

// receiverOf is what the code of a callee calls its own object.
func receiverOf(callee syntax.Node) syntax.Node {
	if callee.Valid() && callee.Kind() == syntax.Member {
		return callee.One(syntax.PartObject)
	}
	return syntax.Node{}
}

// handed notes what a function changes that is called with some arguments.
func (b *summarizer) handed(s *summary, fn, callee syntax.Node, arguments []syntax.Node) {
	receiver, makes := syntax.Node{}, false
	if callee.Valid() {
		receiver = receiverOf(callee)
		decl := b.Identity(callee).Decl
		makes = decl.Valid() && decl.Kind() == syntax.Class
	}
	given := make([]passed, len(arguments))
	for i, a := range arguments {
		kind := a.Attr(syntax.AttrSpread)
		given[i] = passed{label: a.Label(), spread: kind != "", keyed: kind == "map"}
	}
	for _, c := range s.changes {
		does := func() {
			switch {
			case c.of == anArgument:
				if i, known := taken(fn, c.param, given, b.takesSelf(b.rules, fn)); !known {
					b.possibly(func() {
						for _, a := range arguments {
							b.roots(a, c.inside)
						}
					})
				} else if i >= 0 {
					b.roots(arguments[i], c.inside)
				}
			case c.of == aVariable:
				if b.external(c.name.Binding().Scope) {
					b.mark(c)
				} else {
					b.local(c.name.Binding(), c.inside)
				}
			case makes: // the object is new
			case receiver.Valid():
				b.roots(receiver, c.inside)
			default:
				b.mark(c)
			}
		}
		if c.maybe {
			b.possibly(does)
		} else {
			does()
		}
	}
}

// given notes that a call may change all that it gets. A function that is not
// resolved does, and one that is handed a function which changes its own
// arguments.
func (b *summarizer) given(call syntax.Node) {
	callee := call.One(syntax.PartCallee)
	if r := receiverOf(callee); r.Valid() {
		b.roots(r, false)
	} else {
		b.roots(callee, false)
	}
	for _, a := range call.All(syntax.PartArguments) {
		b.roots(a, false)
	}
}

// passesChanger says that a call is given a function that changes its arguments.
func (b *summarizer) passesChanger(call syntax.Node) bool {
	return slices.ContainsFunc(call.Children(), func(a syntax.Node) bool {
		if a.Kind() == syntax.Argument {
			a = a.One(syntax.PartValue)
		}
		return a.Valid() && a.Kind() == syntax.Lambda && slices.ContainsFunc(b.summarize(a).changes, func(c changing) bool { return c.of == anArgument })
	})
}

type visitedVar struct {
	name           resolve.Binding
	inside, unsure bool
}

// roots marks what the value of an expression can belong to.
func (b *summarizer) roots(n syntax.Node, inside bool) {
	b.follow(n, inside)
}

func (b *summarizer) follow(n syntax.Node, inside bool) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Name:
		if slices.Contains(b.rules.MemberSelf.Names, n.Name()) || slices.Contains(b.rules.MemberSelf.Base, n.Name()) {
			b.mark(changing{of: itself, inside: inside})
			return
		}
		name := b.Identity(n).Binding
		if name == (resolve.Binding{}) {
			return
		}
		if b.external(name.Scope) {
			b.mark(changing{name: b.WriteBinding(name), inside: inside})
		} else {
			b.local(name, inside)
		}
	case syntax.Member, syntax.Index:
		b.follow(n.One(syntax.PartObject), true)
	case syntax.Call:
		callee := n.One(syntax.PartCallee)
		if r := receiverOf(callee); r.Valid() {
			callee = r // a method can return its object
		}
		b.possibly(func() {
			b.follow(callee, inside)
			for _, a := range n.All(syntax.PartArguments) {
				b.follow(a, inside)
			}
		})
	case syntax.Argument:
		b.follow(n.One(syntax.PartValue), inside)
	case syntax.Literal, syntax.Lambda, syntax.Function, syntax.Class, syntax.Type:
	default:
		b.possibly(func() {
			for _, c := range n.Children() {
				b.follow(c, inside)
			}
		})
	}
}

// local traces a variable back to the values supplied by its caller.
func (b *summarizer) local(name resolve.Binding, inside bool) {
	key := visitedVar{name: name, inside: inside, unsure: b.unsure}
	if b.visited[key] {
		return
	}
	if b.visited == nil {
		b.visited = map[visitedVar]bool{}
	}
	b.visited[key] = true
	from := b.origins()[name]
	param := b.parameter(name)
	own := func() {
		switch {
		case b.isSelf(name):
			b.mark(changing{of: itself, inside: inside, maybe: b.copies(b.fn.One(syntax.PartReceiver))})
		case param > 0:
			b.mark(changing{of: anArgument, inside: inside, param: param, maybe: b.copies(b.fn.All(syntax.PartParameters)[param-1])})
		}
		for _, o := range from {
			b.follow(o.node, inside || o.inside)
		}
	}
	if len(from) > 1 || len(from) == 1 && (param > 0 || b.isSelf(name)) {
		b.possibly(own) // it is one of them
		return
	}
	own()
}

// copies says that a function may get a value of its own for a parameter.
func (b *summarizer) copies(p syntax.Node) bool {
	if !p.Valid() || len(b.rules.ValueCopies) == 0 {
		return false
	}
	t := p.One(syntax.PartType)
	return !t.Valid() || !slices.Contains([]string{"pointer", "list", "map"}, t.Attr(syntax.AttrForm))
}

func (b *summarizer) isSelf(name resolve.Binding) bool {
	if b.fn.Kind() != syntax.Function || name.Scope != b.fn {
		return false
	}
	own := b.fn.One(syntax.PartReceiver)
	if !own.Valid() && b.takesSelf(b.rules, b.fn) {
		own = b.fn.All(syntax.PartParameters)[0]
	}
	return own.Valid() && names(own.One(syntax.PartTarget), name.Name)
}

// parameter says which parameter a variable is, from 1, or 0.
func (b *summarizer) parameter(name resolve.Binding) int {
	if name.Scope != b.fn {
		return 0
	}
	return 1 + slices.IndexFunc(b.fn.All(syntax.PartParameters), func(p syntax.Node) bool { return names(p.One(syntax.PartTarget), name.Name) })
}

// names says that a target sets a variable, alone or as a part of a pattern.
func names(t syntax.Node, name string) bool {
	return t.Valid() && (t.Name() == name || slices.ContainsFunc(t.Children(), func(c syntax.Node) bool { return names(c, name) }))
}

// origins lists where the local variables of the code get their values from.
func (b *summarizer) origins() map[resolve.Binding][]origin {
	if b.sources == nil {
		b.sources = map[resolve.Binding][]origin{}
		b.collect(b.fn)
	}
	return b.sources
}

func (b *summarizer) collect(n syntax.Node) {
	switch n.Kind() {
	case syntax.Binding:
		targets, values := n.All(syntax.PartTargets), n.All(syntax.PartValues)
		for i, t := range targets {
			if len(values) == len(targets) {
				b.takes(t, origin{node: values[i]})
				continue
			}
			for _, v := range values {
				b.takes(t, origin{v, true})
			}
		}
	case syntax.Loop:
		if t := n.One(syntax.PartTarget); t.Valid() {
			b.takes(t, origin{n.One(syntax.PartOver), true})
		}
	}
	for _, c := range n.Children() {
		b.collect(c)
	}
}

// takes notes the value of each variable in a target.
func (b *summarizer) takes(t syntax.Node, from origin) {
	switch t.Kind() {
	case syntax.Name:
		name := b.Identity(t).Binding
		b.sources[name] = append(b.sources[name], from)
	case syntax.Pattern, syntax.Entry, syntax.Collection, syntax.Binding:
		if t.Kind() == syntax.Pattern && t.Name() != "" {
			name := b.Identity(t).Binding
			b.sources[name] = append(b.sources[name], origin{from.node, true})
		}
		for _, c := range t.Children() {
			b.takes(c, origin{from.node, true})
		}
	}
}

// codeOf reads code that is no function like one, to learn what the calls in it
// can do before it runs.
func (w *walker) codeOf(n syntax.Node) *summary {
	key := summarized{n, strings.Join(w.runners, " ")}
	if s, ok := w.summaries.Load(key); ok {
		w.relies.Add(s.(*summary).relies.Items()...)
		return s.(*summary)
	}
	out := &summary{}
	b := &summarizer{partial: map[syntax.Node]*summary{}, rules: w.rules, runners: w.runners, fn: n, depth: 1, out: out}
	b.Lowerer = w.noting(&out.relies)
	for _, c := range n.Children() {
		b.visit(c)
	}
	w.summaries.Store(key, out)
	w.relies.Add(out.relies.Items()...)
	return out
}
