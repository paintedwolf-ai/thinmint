package lifecycle

import (
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Patch is something that replaces code for longer than one test. It also acts
// on tests that never ask for it, and which ones run after it is not known.
type Patch struct {
	At syntax.Node
	Of resolve.Identity // what it replaces. Without a binding it may be anything in its language
}

// Patches lists those in the files of a language, by file.
func (s *Scan) Patches(language string) []Patch {
	s.mu.Lock()
	all := s.patches[language]
	if all == nil {
		all = sync.OnceValue(func() []Patch {
			var out []Patch
			for _, t := range s.program.Trees() {
				if t.Surface().Name == language {
					out = append(out, s.file(t).patches...)
				}
			}
			return out
		})
		s.patches[language] = all
	}
	s.mu.Unlock()
	return all()
}

// patching looks for patches in the body of one function that the framework
// calls.
type patching struct {
	*engine
	lasting []string                   // the types of what ends its patches when it ends itself
	holders map[syntax.Node]string     // the parameters that hold such a value, made for more than one test, with its type
	made    map[resolve.Binding]string // the variables that hold one that the body makes
	shared  bool                       // the function is a provider that runs once for several tests
	tests   syntax.Node                // where they run inside it, if they do
	found   []Patch
}

// outlasting finds the patches in a file that are made through a shared value,
// and those of the shared providers themselves.
func (e *engine) outlasting(t *syntax.Tree, tests []*Test) []Patch {
	p := &patching{engine: e, lasting: e.EndWithProvider(surface(t.Root()))}
	for _, x := range tests {
		p.holders, p.made, p.shared, p.tests = map[syntax.Node]string{}, nil, false, syntax.Node{}
		for _, in := range x.Inputs {
			if in.Shared && in.Target.Valid() && in.Target.Tree() == t {
				p.hold(in.Target, in.Provided, in.Provider)
			}
		}
		if len(p.holders) > 0 {
			p.look(x.Body)
		}
	}
	seen := map[syntax.Node]bool{}
	for _, s := range e.scopes {
		if s.node.Tree() != t {
			continue
		}
		for _, d := range slices.Concat(s.providers, s.hooks) {
			if d.decl.Tree() != t || seen[d.decl] {
				continue
			}
			seen[d.decl] = true
			p.holders, p.made = map[syntax.Node]string{}, map[resolve.Binding]string{}
			if d.row.Matched == "name" {
				in := &inputs{engine: e, scopes: s.chain(), active: []declared{d}}
				for _, a := range d.body.parameters() {
					from, _ := in.provider(parameterName(a), d.row.Searched)
					if from.row != nil && from.row.Shared {
						p.hold(a, from.row.Provides, from.body.node)
					}
				}
			}
			p.shared, p.tests = (d.row.Shared || d.unknownField("shared")) && d.registers("provider"), aroundOf(d.body)
			if p.shared || len(p.holders) > 0 {
				p.look(d.body.body())
			}
		}
	}
	slices.SortStableFunc(p.found, func(a, b Patch) int { return a.At.Span().Start - b.At.Span().Start })
	return p.found
}

// ends is the type of a value that takes its patches away when it ends itself,
// or empty for any other value.
func (p *patching) ends(id resolve.Identity) string {
	if i := slices.IndexFunc(p.lasting, func(t string) bool { return is(id, t) }); i >= 0 {
		return p.lasting[i]
	}
	return ""
}

// hold notes a parameter that gets such a value from the framework, or from a
// provider of the project that makes one.
func (p *patching) hold(at syntax.Node, provided string, provider syntax.Node) {
	if provided == "" && provider.Valid() && provider.Kind() == syntax.Function {
		provided = p.hands(provider.One(syntax.PartBody))
	}
	if slices.Contains(p.lasting, provided) {
		p.holders[at] = provided
	}
}

// hands is the type of such a value that a body gives to those that ask for it.
func (p *patching) hands(body syntax.Node) string {
	made, given := map[resolve.Binding]string{}, ""
	var look func(n syntax.Node)
	look = func(n syntax.Node) {
		switch n.Kind() {
		case syntax.Function, syntax.Lambda, syntax.Class:
			return
		case syntax.Call:
			p.keeps(n, made)
		case syntax.Yield, syntax.Exit:
			if v := n.One(syntax.PartValue); v.Valid() && given == "" {
				given = p.gives(v, made)
			}
		}
		for _, c := range n.Children() {
			look(c)
		}
	}
	if body.Valid() {
		look(body)
	}
	return given
}

// maker is the type of such a value if a call makes one, and otherwise empty.
func (p *patching) maker(n syntax.Node) string {
	if n.Kind() != syntax.Call {
		return ""
	}
	if t := p.ends(p.Identity(n.One(syntax.PartCallee))); t != "" {
		return t
	}
	return p.ends(p.Type(n))
}

// keeps notes the variable that holds what a call makes. It is false if no
// variable does.
func (p *patching) keeps(n syntax.Node, made map[resolve.Binding]string) bool {
	t, at := p.maker(n), n.Parent()
	if t == "" || at.Kind() != syntax.Binding {
		return false
	}
	targets := at.All(syntax.PartTargets)
	if len(targets) != 1 || targets[0].Kind() != syntax.Name {
		return false
	}
	b := p.Identity(targets[0]).Binding
	if b == (resolve.Binding{}) {
		return false
	}
	made[b] = t
	return true
}

// gives is the type of such a value that a body hands on.
func (p *patching) gives(v syntax.Node, made map[resolve.Binding]string) string {
	if v.Kind() == syntax.Name {
		if t := made[p.Identity(v).Binding]; t != "" {
			return t
		}
	}
	if t := p.maker(v); t != "" {
		return t
	}
	return p.ends(p.Type(v))
}

// holds is the type of a name that makes patches for longer than a test, or
// empty for any other name.
func (p *patching) holds(n syntax.Node) string {
	if n.Kind() != syntax.Name {
		return ""
	}
	id := p.Identity(n)
	for h, t := range p.holders {
		if id.Decl.Valid() && (id.Decl == h || id.Decl == h.One(syntax.PartTarget)) {
			return t
		}
	}
	if !p.shared {
		return ""
	}
	if t := p.made[id.Binding]; t != "" {
		return t
	}
	return p.ends(p.Type(n))
}

// root is what a chain of calls and members begins with.
func root(n syntax.Node) syntax.Node {
	for {
		var next syntax.Node
		switch n.Kind() {
		case syntax.Call:
			next = n.One(syntax.PartCallee)
		case syntax.Member:
			next = n.One(syntax.PartObject)
		}
		if !next.Valid() {
			return n
		}
		n = next
	}
}

func (p *patching) look(n syntax.Node) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Type:
		return
	case syntax.Name, syntax.Member:
		if in := n.Parent().Kind(); in == syntax.Yield || in == syntax.Exit || in == syntax.Binding && slices.Contains(n.Parent().All(syntax.PartTargets), n) {
			if p.gives(n, p.made) != "" {
				return // whoever gets it is asked as well
			}
		}
		if p.holds(n) != "" || p.shared && p.ends(p.Identity(n)) != "" {
			p.found = append(p.found, Patch{At: n}) // what is done with it is not read
			return
		}
	case syntax.Call:
		if p.call(n) {
			return
		}
	case syntax.Resource:
		body := n.One(syntax.PartBody)
		if !p.shared || p.tests.Valid() && within(p.tests, n) {
			break
		}
		// What the block itself replaces is back when the block ends.
		p.shared = false
		for _, c := range n.Children() {
			if c != body {
				p.look(c)
			}
		}
		p.shared = true
		p.look(body)
		return
	}
	for _, c := range n.Children() {
		p.look(c)
	}
}

// call reads a call that makes a patch, or a value that makes them.
func (p *patching) call(n syntax.Node) bool {
	from, callee := root(n), n.One(syntax.PartCallee)
	held := p.holds(from)
	in := p.context()
	in.Known = func(x syntax.Node) (checks.Held, bool) {
		if held == "" || x != from {
			return checks.Held{}, false
		}
		return checks.Held{Identity: resolve.Identity{Outcome: resolve.External, Module: held}}, true
	}
	read, ok := checks.Read(in, n)
	if !ok {
		in := n.Parent().Kind()
		return p.shared && (p.keeps(n, p.made) || p.maker(n) != "" && (in == syntax.Yield || in == syntax.Exit))
	}
	for _, s := range read.Steps {
		if held != "" && slices.Contains(s.Unknown, "during") || held == "" && p.shared && s.Row.Replaces != nil {
			if of, acts := p.replaced(s); acts {
				p.found = append(p.found, Patch{s.At, of})
			}
		}
	}
	for _, c := range n.Children() {
		if c != callee {
			p.look(c)
		}
	}
	return true
}

// replaced is what a step puts something else in the place of. acts is false if
// it changes nothing that the source declares, such as the environment.
func (p *patching) replaced(s checks.Step) (of resolve.Identity, acts bool) {
	if s.Row.Replaces == nil {
		for _, o := range s.Operands {
			if !o.Node.Valid() {
				continue
			}
			if text, ok := p.constantText(o.Node); ok {
				of = p.Path(o.Node, text)
				return of, of.Outcome == resolve.Definite
			}
			of = p.Identity(o.Node)
			return of, of.Outcome != resolve.External
		}
		return of, false
	}
	if at := s.Replaces.Path; at.Valid() {
		if text, ok := p.constantText(at); ok {
			of = p.Path(at, text)
		}
		return of, true
	}
	if object := s.Replaces.Object; object.Valid() && s.Replaces.Member.Valid() {
		name, ok := p.constantText(s.Replaces.Member)
		in := p.Identity(object)
		if ok && (in.Outcome == resolve.External || in.Outcome == resolve.Definite && (in.Decl.Kind() == syntax.Module || in.Decl.Kind() == syntax.Class)) {
			of = p.Named(in, name)
		}
	}
	return of, true
}
