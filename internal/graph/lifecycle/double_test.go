package lifecycle

import (
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// double stands in for the resolver. A name is what the file declares first,
// then an import, then a name that the runner supplies.
type double struct {
	assumed []resolve.Assumption // what every import and every kind of a name stands on
	kinds   map[string]string    // name to the kind of its value
	imports map[string]string    // name to module
	members map[string]string    // name to the module it is a member of
	ambient []string
	alias   map[string]string // the name that an import gives to what another file declares
	trees   map[string]*syntax.Tree
}

func (d *double) Tree(name string) (*syntax.Tree, bool) {
	t, ok := d.trees[name]
	return t, ok
}

func (d *double) Identity(n syntax.Node) resolve.Identity {
	if !n.Valid() { // the callee of a fragment
		return resolve.Identity{Reason: "nothing is named"}
	}
	switch n.Kind() {
	case syntax.Call:
		return d.Identity(n.One(syntax.PartCallee))
	case syntax.Type:
		return d.Identity(n.One(syntax.PartName))
	case syntax.Member:
		id := d.Identity(n.One(syntax.PartObject))
		if id.Outcome != resolve.External {
			return resolve.Identity{Reason: "a member of something in the tree"}
		}
		id.Members = append(append([]string{}, id.Members...), n.One(syntax.PartName).Name())
		return id
	case syntax.Name:
		if decl := declaredIn(n.Tree().Root(), n.Name()); decl.Valid() {
			return resolve.Identity{Outcome: resolve.Definite, Decl: decl}
		}
		name := n.Name()
		if as, ok := d.alias[name]; ok {
			name = as
		}
		for _, other := range d.trees {
			if decl := declaredIn(other.Root(), name); decl.Valid() {
				return resolve.Identity{Outcome: resolve.Definite, Decl: decl}
			}
		}
		if module, ok := d.imports[n.Name()]; ok {
			return resolve.Identity{Outcome: resolve.External, Module: module, Assumed: d.assumed}
		}
		if module, ok := d.members[n.Name()]; ok {
			return resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{n.Name()}}
		}
		for _, name := range d.ambient {
			if name == n.Name() {
				return resolve.Identity{Outcome: resolve.External, Members: []string{name}}
			}
		}
	}
	return resolve.Identity{Reason: "not declared"}
}

func declaredIn(root syntax.Node, name string) syntax.Node {
	for _, n := range root.All(syntax.PartItems) {
		if declaredName(n) == name {
			if n.Kind() == syntax.Binding {
				return n.One(syntax.PartTargets)
			}
			return n
		}
	}
	return syntax.Node{}
}

func (d *double) Functions(n syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	if n.Kind() == syntax.Lambda {
		return []syntax.Node{n}, true, nil
	}
	id := d.Identity(n)
	return []syntax.Node{id.Decl}, id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Function, id.Assumed
}

func (d *double) Constant(n syntax.Node) (resolve.Constant, bool) {
	out := resolve.Constant{At: n}
	switch n.Kind() {
	case syntax.Literal:
		out.Literal = n.Literal()
		return out, true
	case syntax.Collection:
		for _, v := range entryValues(n) {
			c, ok := d.Constant(v)
			if !ok {
				return out, false
			}
			out.Items = append(out.Items, c)
		}
		return out, true
	case syntax.Name:
		if id := d.Identity(n); id.Outcome == resolve.Definite {
			if v := valueOf(id.Decl.Parent()); v.Valid() {
				return d.Constant(v)
			}
		}
	}
	return out, false
}

func (d *double) Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	classes, outside := []syntax.Node{class}, []resolve.Base(nil)
	for _, b := range class.All(syntax.PartBases) {
		id := d.Identity(b)
		if id.Outcome != resolve.Definite {
			outside = append(outside, resolve.Base{At: b, Identity: id})
			continue
		}
		more, out, _ := d.Lineage(id.Decl)
		classes, outside = append(classes, more...), append(outside, out...)
	}
	return classes, outside, nil
}

// run discovers the tests of a file made of these items, with the tables that
// come with thinmint.
func run(t *testing.T, surface, name string, items ...*syntax.Draft) ([]*Test, []Unclassified) {
	t.Helper()
	return runWith(t, surface, name, nil, items...)
}

func runWith(t *testing.T, surface, name string, others map[string][]*syntax.Draft, items ...*syntax.Draft) ([]*Test, []Unclassified) {
	t.Helper()
	d := &double{
		imports: map[string]string{"pytest": "pytest", "unittest": "unittest", "plugin": "plugin", "tokio": "tokio", "junit": "org.junit.jupiter.api", "sys": "sys"},
		ambient: map[string][]string{
			"rb": strings.Fields("RSpec describe xdescribe fdescribe it xit fit pending before after around let let! subject shared_examples"),
			"rs": strings.Fields("ignore should_panic"),
		}[surface],
		trees: map[string]*syntax.Tree{},
	}
	s := st.Surface(t, surface)
	for file, items := range others {
		d.trees[file] = st.File(t, s, file, items...)
	}
	tree := st.File(t, s, name, items...)
	d.trees[path.Clean(name)] = tree
	return discover(d, frameworks.Builtin(), nil, tree)
}

func text(s string) *syntax.Draft { return st.Lit("text", s) }
func num(s string) *syntax.Draft  { return st.Lit("number", s) }
func flag(v string) *syntax.Draft { return st.Lit("bool", v) }

func dotted(name string) *syntax.Draft {
	parts := strings.Split(name, ".")
	out := st.Name(parts[0])
	for _, p := range parts[1:] {
		out = st.Dot(out, p)
	}
	return out
}

func with(d *syntax.Draft, options ...st.Option) *syntax.Draft {
	for _, o := range options {
		o(d)
	}
	return d
}

func label(name string, value *syntax.Draft) *syntax.Draft {
	return st.N(syntax.Argument, st.A(syntax.AttrLabel, name), st.P(syntax.PartValue, value))
}

func on(marks ...*syntax.Draft) st.Option {
	return func(d *syntax.Draft) {
		for _, m := range marks {
			st.P(syntax.PartAnnotations, st.N(syntax.Annotation, st.P(syntax.PartValue, m)))(d)
		}
	}
}

func takes(names ...string) st.Option {
	return func(d *syntax.Draft) {
		for _, n := range names {
			st.P(syntax.PartParameters, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name(n))))(d)
		}
	}
}

func class(name string, bases []*syntax.Draft, members ...*syntax.Draft) *syntax.Draft {
	return st.N(syntax.Class, st.A(syntax.AttrForm, "class"), st.A(syntax.AttrName, name), st.P(syntax.PartBases, bases...), st.P(syntax.PartMembers, members...))
}

func list(values ...*syntax.Draft) *syntax.Draft {
	d := st.N(syntax.Collection, st.A(syntax.AttrForm, "list"))
	for _, v := range values {
		st.P(syntax.PartEntries, st.N(syntax.Entry, st.P(syntax.PartValue, v)))(d)
	}
	return d
}

// block makes a call that takes its code after its arguments.
func block(name string, args []*syntax.Draft, body ...*syntax.Draft) *syntax.Draft {
	return with(st.Call(dotted(name), args...), st.P(syntax.PartBlock, st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(body...)))))
}

func texts(s ...string) []*syntax.Draft {
	var out []*syntax.Draft
	for _, v := range s {
		out = append(out, text(v))
	}
	return out
}

func gaps(t *Test) string {
	var out []string
	for _, g := range t.Gaps {
		out = append(out, g.Reason)
	}
	return strings.Join(out, "; ")
}

func state(v Verdict) string {
	switch {
	case v.Runs:
		return "runs"
	case v.Never:
		return "never"
	case len(v.When) > 0:
		return "when"
	}
	return "unknown"
}

// Declares also finds the functions of the file that name the class as their
// receiver.
func (d *double) Declares(class syntax.Node) []syntax.Node {
	out := class.All(syntax.PartMembers)
	for _, n := range class.Tree().Root().All(syntax.PartItems) {
		if n.Kind() != syntax.Function {
			continue
		}
		if r := n.One(syntax.PartReceiver); r.Valid() && d.Identity(r.One(syntax.PartType)).Decl == class {
			out = append(out, n)
		}
	}
	return out
}

func (d *double) Member(resolve.Identity, syntax.Node) resolve.Identity { return resolve.Identity{} }
func (d *double) Spelling(syntax.Node) (string, bool)                   { return "", false }
func (d *double) Named(resolve.Identity, string) resolve.Identity       { return resolve.Identity{} }
func (d *double) Path(syntax.Node, string) resolve.Identity             { return resolve.Identity{} }

// Kinds knows what is written as a literal or a collection, and the names in kinds.
func (d *double) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	if kind, ok := d.kinds[n.Name()]; ok && n.Kind() == syntax.Name {
		return []string{kind}, d.assumed
	}
	if n.Kind() == syntax.Literal || n.Kind() == syntax.Collection {
		return []string{n.Attr(syntax.AttrForm)}, nil
	}
	return nil, nil
}

// Type knows a value that is made where it is asked for.
func (d *double) Type(n syntax.Node) resolve.Identity { return d.Identity(n) }

func (d *double) LibraryMember(syntax.Node) resolve.LibraryRole             { return resolve.NonModular }
func (d *double) TestWrites([]syntax.Node) (map[resolve.Binding]bool, bool) { return nil, false }

func (d *double) Visible(string) []*syntax.Tree {
	var out []*syntax.Tree
	for _, name := range slices.Sorted(maps.Keys(d.trees)) {
		out = append(out, d.trees[name])
	}
	return out
}

// discover reads one tree with a stand-in for the resolver.
func discover(p program, set *frameworks.Set, support map[string][]byte, t *syntax.Tree) ([]*Test, []Unclassified) {
	if d, ok := p.(*double); ok && d.trees == nil {
		d.trees = map[string]*syntax.Tree{t.Path(): t}
	}
	f := newScan(p, set, support).file(t)
	if f.err != nil {
		panic(f.err)
	}
	return f.tests, f.open
}
