package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

type draft = *syntax.Draft

// written resolves the names of one hand-built file by the scopes in it.
type written struct {
	file   syntax.Node
	writes *resolve.Program
}

func newWritten(file syntax.Node) written {
	return written{file: file, writes: resolve.New(nil, nil, nil, nil)}
}

func (w written) WriteBinding(b resolve.Binding) resolve.Write { return w.writes.WriteBinding(b) }

// scopeOf lists the nodes that a scope declares, by name.
func (w written) scopeOf(scope syntax.Node) map[string]syntax.Node {
	out := map[string]syntax.Node{}
	locals := string(scope.Tree().Surface().Rules.ScopeLocals)
	declare := func(name string, n syntax.Node) {
		if _, ok := out[name]; !ok && name != "" {
			out[name] = n
		}
	}
	for _, p := range scope.All(syntax.PartParameters) {
		declare(parameterName(p), p)
	}
	if t := scope.One(syntax.PartTarget); t.Valid() && t.Kind() == syntax.Name {
		declare(t.Name(), t)
	}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		switch n.Kind() {
		case syntax.Function, syntax.Class:
			declare(n.Name(), n)
			return
		case syntax.Lambda:
			return
		case syntax.Block:
			if locals == "block" && n != scope {
				return
			}
		case syntax.Binding:
			for _, t := range n.All(syntax.PartTargets) {
				if t.Kind() == syntax.Name && (n.Has(syntax.IsDeclares) || locals == "function") && (locals == "block" || scope.Kind() != syntax.Handler) {
					declare(t.Name(), t)
				}
			}
		}
		for _, c := range n.Children() {
			visit(c)
		}
	}
	for _, c := range scope.Children() {
		visit(c)
	}
	return out
}

func (w written) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Function, syntax.Class:
		return resolve.Identity{Outcome: resolve.Definite, Decl: n, Binding: resolve.Binding{Scope: n.Parent(), Name: n.Name()}}
	case syntax.Name:
	case syntax.Parameter:
		return resolve.Identity{Outcome: resolve.Definite, Decl: n, Binding: resolve.Binding{Scope: n.Parent(), Name: parameterName(n)}}
	default:
		return resolve.Identity{}
	}
	block := string(n.Tree().Surface().Rules.ScopeLocals) == "block"
	for s := n.Parent(); s.Valid(); s = s.Parent() {
		k := s.Kind()
		if k != syntax.Function && k != syntax.Lambda && k != syntax.Module && k != syntax.Handler && (k != syntax.Block || !block) {
			continue
		}
		if d, ok := w.scopeOf(s)[n.Name()]; ok {
			return resolve.Identity{Outcome: resolve.Definite, Decl: d, Binding: resolve.Binding{Scope: s, Name: n.Name()}}
		}
	}
	if n.Name() == "begin" {
		return resolve.Identity{Outcome: resolve.External, Module: "tool", Members: []string{"begin"}}
	}
	if n.Name() == "AnyError" {
		name := strings.Split(rootFailure[n.Tree().Surface().Name], ".")
		return resolve.Identity{Outcome: resolve.External, Module: name[0], Members: name[1:]}
	}
	if strings.HasSuffix(n.Name(), "Error") {
		module := map[string]string{"py": "builtins", "js": "globalThis"}[n.Tree().Surface().Name]
		return resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{n.Name()}}
	}
	return resolve.Identity{Binding: resolve.Binding{Module: "?", Name: n.Name()}}
}

func (w written) Functions(n syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	if d := w.Identity(n).Decl; d.Valid() && d.Kind() == syntax.Function {
		return []syntax.Node{d}, true, nil
	}
	return nil, false, nil
}

func (written) Kept(syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) { return nil, true, nil }
func (written) Constant(n syntax.Node) (resolve.Constant, bool) {
	if n.Kind() != syntax.Literal {
		return resolve.Constant{}, false
	}
	return resolve.Constant{At: n, Literal: n.Literal()}, true
}

func (w written) Path(at syntax.Node, text string) resolve.Identity {
	d, ok := w.scopeOf(w.file)[text]
	if !ok {
		return resolve.Identity{}
	}
	return resolve.Identity{Outcome: resolve.Definite, Decl: d, Binding: resolve.Binding{Scope: w.file, Name: text}}
}

func (w written) Touches(n syntax.Node) resolve.Touch {
	out := resolve.Touch{Complete: true}
	var visit func(syntax.Node, bool)
	visit = func(c syntax.Node, inner bool) {
		if (c.Kind() == syntax.Opaque || c.Kind() == syntax.Loss) && !c.Has(syntax.IsComplete) {
			out.Complete = false
		}
		if c.Kind() == syntax.Name {
			if b := w.Identity(c).Binding; b.Scope.Valid() && (b.Scope == n || !within(b.Scope, n)) {
				switch p := c.Parent(); {
				case p.Kind() == syntax.Binding && slices.Contains(p.All(syntax.PartTargets), c):
					if !out.WritesTo(b) {
						out.Writes = append(out.Writes, w.WriteBinding(b))
					}
				case inner:
					out.Captures = append(out.Captures, b)
				default:
					out.Reads = append(out.Reads, b)
				}
			}
		}
		for _, x := range c.Children() {
			visit(x, inner || c.Kind() == syntax.Lambda)
		}
	}
	visit(n, false)
	return out
}

func (written) Member(resolve.Identity, syntax.Node) resolve.Identity { return resolve.Identity{} }
func (written) Named(resolve.Identity, string) resolve.Identity       { return resolve.Identity{} }
func (written) LibraryMember(syntax.Node) resolve.LibraryRole         { return resolve.NonModular }
func (written) TestCode(syntax.Node) (is, known bool)                 { return true, true }
func (written) Handle(string, string) bool                            { return true }
func (written) SuiteBase(string, resolve.Identity) bool               { return false }

// Registers says that begin(function) starts a test inside the running one.
func (written) Registers(_ string, id resolve.Identity) (*frameworks.LifecycleRow, int) {
	if id.Outcome != resolve.External || id.Module != "tool" || !slices.Equal(id.Members, []string{"begin"}) {
		return nil, 0
	}
	return &frameworks.LifecycleRow{Registers: "test"}, 0
}

// rootFailure is a type that covers the failure of the tool in these tests.
var rootFailure = map[string]string{"py": "builtins.Exception", "js": "globalThis.Error"}

func (written) Bases(surface, failure string) ([]string, bool) {
	return []string{rootFailure[surface]}, failure == "tool.Failed"
}
func (written) Row(n syntax.Node) *frameworks.CheckRow {
	if n.Kind() == syntax.Name {
		if r, ok := rows[n.Name()]; ok {
			return &r
		}
	}
	return nil
}
func (written) BoundReceiver(resolve.Binding) (syntax.Node, []resolve.Assumption) {
	return syntax.Node{}, nil
}
func (written) InstanceField(resolve.Binding) bool { return false }
func (written) Rewritten(resolve.Binding) bool     { return false }
func (written) Lineage(c syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	return []syntax.Node{c}, nil, nil
}

// rows gives a meaning to the calls that the hand-built tests make.
var rows = map[string]frameworks.CheckRow{
	"check":   {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "throw"},
	"equal":   {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Equal}, Failure: "throw"},
	"note":    {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "record"},
	"must":    {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "end_test"},
	"fail":    {Effect: "failure", Failure: "throw"},
	"mark":    {Effect: "failure", Failure: "record"},
	"stop":    {Effect: "failure", Failure: "end_test"},
	"skip":    {Effect: "skip"},
	"skipif":  {Effect: "skip", SkipWhen: "true"},
	"raises":  {Effect: "check", Use: "must_fail", Failure: "throw"},
	"absorb":  {Effect: "protects"},
	"size":    {Effect: "size"},
	"same":    {Effect: "comparison", Meaning: frameworks.Meaning{Kind: frameworks.Equal}, Chaining: frameworks.Chaining{Returns: "passed"}},
	"less":    {Effect: "comparison", Meaning: frameworks.Meaning{Kind: frameworks.Lt}, Chaining: frameworks.Chaining{Returns: "passed"}},
	"diff":    {Effect: "comparison", Meaning: frameworks.Meaning{Kind: frameworks.Equal}, Chaining: frameworks.Chaining{Returns: "difference"}},
	"holds":   {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "record", Chaining: frameworks.Chaining{Returns: "passed"}},
	"on":      {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "throw"}, // on(handle, value)
	"all":     {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy, Each: true}, Failure: "throw"},
	"expects": {Effect: "check", Meaning: frameworks.Meaning{NeverAccepts: []string{"tool.Failed"}}, Use: "must_fail", Failure: "throw"},
	"assert":  {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Truthy}, Failure: "throw", Throws: "tool.Failed"},
}

// Matcher knows near(x), which accepts what is at most 1 away from x.
func (w written) Matcher(_ []string, _ checks.Known, n syntax.Node) (checks.Expression, bool) {
	callee := n.One(syntax.PartCallee)
	if n.Kind() != syntax.Call || callee.Kind() != syntax.Name || callee.Name() != "near" {
		return checks.Expression{}, false
	}
	row := &frameworks.CheckRow{Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Equal}}
	return checks.Expression{Steps: []checks.Step{{At: n, Row: row, Kind: frameworks.Equal, Compares: []frameworks.Comparison{"close"}, Operands: []checks.Operand{
		{Role: frameworks.AsExpected, Node: n.All(syntax.PartArguments)[0].One(syntax.PartValue)},
		{Role: frameworks.AsTolerance, Row: frameworks.Operand{Unit: "absolute"}, Value: frameworks.Constant{Form: "number", Text: "1"}},
	}}}}, true
}

func (w written) Read(_ []string, _ checks.Known, call syntax.Node) (checks.Expression, bool) {
	callee := call.One(syntax.PartCallee)
	if callee.Valid() && callee.Kind() == syntax.Member {
		return readDouble(call, callee.One(syntax.PartName).Name())
	}
	if !callee.Valid() || callee.Kind() != syntax.Name || w.Identity(callee).Decl.Valid() {
		return checks.Expression{}, false
	}
	if callee.Name() == "begin" {
		return checks.Expression{Gaps: []checks.Gap{{At: callee, Reason: "no check"}}}, true
	}
	if e, ok := readDouble(call, callee.Name()); ok {
		return e, true
	}
	if e, ok := readCalling(call, callee.Name()); ok {
		return e, true
	}
	row, ok := rows[callee.Name()]
	if !ok {
		return checks.Expression{}, false
	}
	s := checks.Step{At: call, Row: &row, Kind: row.Kind, Compares: row.Compares, Joined: checks.Join(row.Joins), Subject: checks.Subject{Use: row.Use, View: row.View}}
	var values []syntax.Node
	for _, a := range call.All(syntax.PartArguments) {
		values = append(values, a.One(syntax.PartValue))
	}
	operand := map[string]frameworks.Role{"skip": frameworks.AsCondition, "check": frameworks.AsExpected, "comparison": frameworks.AsExpected}[row.Effect]
	if callee.Name() == "on" {
		s.Operands = []checks.Operand{{Role: frameworks.AsHandle, Node: values[0]}}
		values = values[1:]
	}
	switch {
	case row.Use == "must_fail" || row.Effect == "protects":
		if len(values) > 0 {
			s.Operands = []checks.Operand{{Role: frameworks.AsFailure, Node: values[0]}}
		}
		s.Subject.Source.From = "block"
		if len(values) > 1 {
			s.Subject.Source.From, s.Subject.Node = "argument", values[1]
		}
	default:
		if row.Effect != "skip" && len(values) > 0 {
			s.Subject.Node, values = values[0], values[1:]
		}
		for _, v := range values {
			s.Operands = append(s.Operands, checks.Operand{Role: operand, Node: v})
		}
	}
	return checks.Expression{Steps: []checks.Step{s}, Value: checks.Returned{Is: row.Returns}}, true
}

// lowered lowers the first function of a file as a test.
func lowered(t *testing.T, surface string, items ...draft) *walker {
	t.Helper()
	tree := st.File(t, st.Surface(t, surface), "test", items...)
	fn := tree.Root().All(syntax.PartItems)[0]
	l := with(newWritten(tree.Root()))
	test := &lifecycle.Test{Name: fn.Name(), Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}}
	for _, p := range fn.All(syntax.PartParameters) {
		test.Inputs = append(test.Inputs, lifecycle.Input{Target: p, Name: parameterName(p), Through: "parameter", Provided: "test"})
	}
	return (&fileWalk{Lowerer: l}).walk(test, nil, 0, l.budget)
}

// on makes a call of a name with names as arguments.
func on(callee string, arguments ...string) draft {
	var names []draft
	for _, a := range arguments {
		names = append(names, st.Name(a))
	}
	return st.Call(st.Name(callee), names...)
}

// shown writes each path as the checks and exits on it, in order.
func shown(w *walker) []string {
	names := map[int]string{}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if n.Kind() == syntax.Name {
			names[n.Span().Start] = n.Name()
		}
		for _, c := range n.Children() {
			visit(c)
		}
	}
	source := w.meanings
	for noted, ok := source.(relying); ok; noted, ok = source.(relying) {
		source = noted.meanings
	}
	visit(source.(written).file)
	var out []string
	for _, p := range w.test.Paths {
		out = append(out, shownPath(w.test, p, names))
	}
	slices.Sort(out)
	return out
}

func shownPath(t *graph.Test, p *graph.Path, names map[int]string) string {
	type entry struct {
		order int
		text  string
	}
	var entries []entry
	for _, c := range p.Checks {
		var on []string
		for _, o := range c.Operands {
			on = append(on, names[o.Span.Start])
		}
		entries = append(entries, entry{t.CheckOrder(c), strings.TrimSpace(c.Kind + " " + strings.Join(on, ",") + " " + strings.TrimSuffix(c.Variant, "root_failure"))})
	}
	for _, e := range p.Exits {
		text := string(e.Kind)
		if e.Caught {
			text = "caught " + text
		}
		entries = append(entries, entry{e.Order, text})
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return a.order - b.order })
	var texts []string
	for _, e := range entries {
		texts = append(texts, e.text)
	}
	if p.Unknown {
		texts = append(texts, "unknown")
	}
	return strings.Join(texts, "; ")
}

// expect compares the paths of the same test on two dissimilar surfaces.
func expect(t *testing.T, build func() []draft, want ...string) {
	t.Helper()
	slices.Sort(want)
	for _, surface := range []string{"py", "js"} {
		if got := shown(lowered(t, surface, build()...)); !slices.Equal(got, want) {
			t.Errorf("%s:\n got  %q\n want %q", surface, got, want)
		}
	}
}
