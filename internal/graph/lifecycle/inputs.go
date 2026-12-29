package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxProviders = 32 // providers that take providers

// inputs finds what supplies the parameters, fields and names of one test.
type inputs struct {
	*engine
	scopes    []*scope                // around the test, outermost first
	active    []declared              // the providers being made, outermost first
	plan      *schedule               // established before resolving provider dependencies
	ran       map[syntax.Node]bool    // the providers already scheduled
	taken     map[syntax.Node][]Input // what each provider takes. It is made once, and the first that takes it decides
	rows      []string                // the names that the rows of the test fill, also for its providers
	test      *Test                   // which relies on what its providers rely on
	gaps      *[]Gap
	unplaced  []syntax.Node // the table may supply these, but its width is unknown
	openNames bool          // unknown columns may override any provider dependency
}

// within looks from one of the scopes around the test instead of the innermost.
func (in *inputs) within(s *scope) *inputs {
	out := *in
	if i := slices.Index(in.scopes, s); i >= 0 {
		out.scopes = in.scopes[:i+1]
	}
	return &out
}

// making looks for what a provider takes. That is from the test and not from the
// place of the provider, so what replaces a provider for the test also does for
// the others that take it.
func (in *inputs) making(d declared) *inputs {
	out := *in
	out.active = append(slices.Clip(in.active), d)
	return &out
}

func (in *inputs) gap(at syntax.Node, reason string) {
	*in.gaps = append(*in.gaps, Gap{At: at, Reason: reason, Rows: slices.Contains(in.unplaced, at)})
}

const unsupplied = "nothing in the tree supplies this parameter"

// fields lists the members whose value the class itself states.
func (in *inputs) fields() []Input {
	var out []Input
	for _, s := range in.scopes {
		if s.kind != inClass {
			continue
		}
		for _, c := range s.family() {
			for _, m := range in.members(c) {
				if value := valueOf(m); m.Kind() == syntax.Field && value.Valid() {
					out = append(out, Input{Target: m, Name: m.Name(), Through: "field", Provider: value, Shared: m.Has(syntax.IsStatic)})
				}
			}
		}
	}
	return out
}

// reserve keeps the targets of every unread source before providers are
// scheduled. A loop binds its own variables and a suite its own parameters.
func (in *inputs) reserve(f *found) []syntax.Node {
	var out []syntax.Node
	var setup syntax.Node
	for _, r := range f.sources() {
		if r.row == nil {
			continue
		}
		rows := r.row.Rows
		params := r.params
		switch {
		case r.unknownField("rows"):
			in.openNames, setup = true, r.at
		case rows == nil:
			continue
		case rows.Reach == "names" && len(rows.Names) > 0:
			names, _ := columnNames(in.reader, r.role)
			// Generated columns can run their providers. Unknown names
			// also leave open which providers the test needs.
			if len(names) == 0 || rows.Source == "generated" {
				setup = r.at
			}
			if len(names) == 0 {
				in.openNames = true
				break
			}
			in.rows = append(in.rows, names...)
			for _, p := range params {
				if slices.Contains(names, parameterName(p)) {
					out = append(out, p)
				}
			}
			continue
		case rows.Reach == "value" && len(params) > 0 && !slices.ContainsFunc(params, variadic):
			out = append(out, params[0])
			continue
		}
		in.unplaced = append(in.unplaced, params...)
	}
	if setup.Valid() && f.row != nil && f.row.Through == "parameter" && f.row.Matched == "name" {
		in.gap(setup, "a table may require provider setup that is not followed")
	}
	return out
}

func (in *inputs) callback(f *found, supplied []syntax.Node) []Input {
	r := f.role
	wrapped := false
	for _, o := range f.others {
		if !o.registers("rows") {
			continue
		}
		if wrapped || o.row.RowArgumentsOnly || o.unknownField("row_arguments_only") {
			r = role{}
			break
		}
		wrapped = true
	}
	if !in.test.RowsUnknown {
		if g, ok := completionGap(f.decl, f.body, r.row, supplied, "test"); ok {
			in.gap(g.At, g.Reason)
		} else if r.unknownField("completion_parameter") && hasMatchingCompletionParam(f.body, supplied, r.completionPositions) {
			in.gap(f.decl, "a callback may control test completion")
		}
	}
	return in.of(f.body, r, supplied)
}

func hasMatchingCompletionParam(c callable, supplied []syntax.Node, positions []int) bool {
	if !c.valid() {
		return false
	}
	if c.node.One(syntax.PartUnread).Valid() {
		return true
	}
	rem := 0
	for _, p := range c.parameters() {
		if p.One(syntax.PartDefault).Valid() || variadic(p) {
			break
		}
		if slices.Contains(supplied, p) {
			continue
		}
		rem++
	}
	for _, pos := range positions {
		if pos >= 0 && pos < rem {
			return true
		}
	}
	return false
}

// of lists the inputs of the parameters of a function that the framework calls.
// supplied holds those that a row of values fills. They come before a value that
// the framework provides by position.
func (in *inputs) of(c callable, r role, supplied []syntax.Node) []Input {
	var out []Input
	matched := ""
	if r.row != nil && r.row.Through == "parameter" {
		matched = r.row.Matched
	}
	provided := false
	open := slices.ContainsFunc([]string{"through", "matched", "provides"}, r.unknownField)
	completion, hasCompletion := completionParameter(c, r.row, supplied)
	for _, p := range c.parameters() {
		if slices.Contains(supplied, p) {
			continue
		}
		// A runner can identify its own handle by type among generated
		// arguments. A separate row wrapper has no such guarantee.
		unplaced := slices.Contains(in.unplaced, p)
		typed := !unplaced || r.registers("test") && !r.unknownField("rows") && r.row.Rows != nil && r.row.Rows.Source == "generated" && r.row.Rows.Reach == ""
		if t := parameterType(p); typed && matched == "position" && !provided && r.row.Provides != "" && t.Valid() && is(in.Identity(t), r.row.Provides) {
			provided = true // its type says which one it is
			out = append(out, Input{Target: p, Name: parameterName(p), Through: "parameter", Provided: r.row.Provides})
			continue
		}
		switch {
		case open:
			in.gap(p, "what the framework passes here is not known")
		case matched == "position" && !provided && !unplaced:
			provided = true
			out = append(out, Input{Target: p, Name: parameterName(p), Through: "parameter", Provided: r.row.Provides})
		case p.One(syntax.PartDefault).Valid():
		case unplaced:
			in.gap(p, unsupplied)
		case hasCompletion && p == completion:
		case matched == "name":
			out = append(out, in.named(p, r))
		case matched == "type":
			out = append(out, in.typed(p))
		default:
			in.gap(p, unsupplied)
		}
	}
	return out
}

// named finds the provider with the name of a parameter.
func (in *inputs) named(p syntax.Node, r role) Input {
	input := Input{Target: p, Name: parameterName(p), Through: "parameter"}
	d, reason := in.provider(input.Name, r.row.Searched)
	if reason != "" {
		in.gap(p, reason)
		return input
	}
	if d.row == nil {
		in.gap(p, "a row of the test replaces what a provider takes")
		return input
	}
	in.test.assume(d.role)
	input.Provided, input.Shared = d.row.Provides, d.row.Shared
	if !d.decl.Valid() {
		input.Supplier = Supplier{Framework: d.origin.Framework, Name: d.origin.Name}
		return input
	}
	if d.unknownField("shared") {
		in.gap(p, "how long a provided value lives is not known")
	}
	*in.gaps = append(*in.gaps, d.open()...)
	if d.row.Rows != nil || d.unknownField("rows") {
		in.gap(p, "a provider supplies more than one value")
	}
	input.Provider = d.body.node
	if len(in.active) > maxProviders {
		in.gap(p, "too many providers take each other")
		return input
	}
	takes, ok := in.taken[d.decl]
	if !ok {
		takes = in.making(d).of(d.body, d.role, nil)
		in.taken[d.decl] = takes
		// Wider-scoped requests precede per-test hooks, even when only
		// needed through another parameter.
		if input.Shared && d.row.Through == "parameter" && !d.runsUnasked() && !in.ran[d.decl] {
			in.ran[d.decl] = true
			h := d.hook()
			h.Inputs = takes
			in.plan.around(planned{d, h})
		}
	}
	input.Inputs = takes
	return input
}

// provider looks for a name in the places that a row lists, the nearest to the
// test first. A provider that is being made is passed over, so one that takes its
// own name, itself or through others, gets the next one further out.
func (in *inputs) provider(name string, searched []string) (declared, string) {
	if in.openNames {
		return declared{}, "an unknown column may replace this provider"
	}
	if slices.Contains(in.rows, name) {
		if in.test.RowsUnknown {
			return declared{}, "a table column may replace this provider"
		}
		return declared{}, "" // a direct column requires no provider setup
	}
	making := 0
	for _, d := range in.active {
		if slices.Contains(d.names, name) {
			making++
		}
	}
	for _, where := range searched {
		for _, at := range in.places(where) {
			var match []declared
			for _, d := range at.providers {
				if slices.Contains(d.names, name) && !in.hidden(d, at.derived) {
					match = append(match, d)
				}
			}
			switch {
			case len(match) == 0:
				continue
			case len(match) > 1 || match[0].mark.unsure || len(match[0].mark.when) > 0:
				return declared{}, "more than one declaration may supply this parameter"
			case making > 0:
				making--
				continue
			}
			return match[0], ""
		}
	}
	for _, r := range in.provisions(surface(in.scopes[0].node)) {
		if r.row.Registers == "provider" && r.row.By == "" && r.origin.Name == name {
			return declared{role: role{origin: r.origin, row: r.row}}, ""
		}
	}
	return declared{}, unsupplied
}

// offering is a scope that can hold providers, with the classes derived from it.
type offering struct {
	*scope
	derived []*scope
}

// places lists the scopes that a word or file name in a row stands for.
func (in *inputs) places(where string) []offering {
	var out []offering
	if where != inFile && where != inClass {
		for _, s := range in.outward(in.scopes[0].node.Tree(), where) {
			out = append(out, offering{scope: s})
		}
		return out
	}
	for _, s := range slices.Backward(in.scopes) {
		if s.kind == where {
			family := s.family()
			for i, c := range slices.Backward(family) {
				out = append(out, offering{c, family[i+1:]})
			}
		}
	}
	return out
}

// hidden reports whether a derived class has another member with the name of a
// provider. The class then does not have the provider at all.
func (e *engine) hidden(d declared, derived []*scope) bool {
	return slices.ContainsFunc(derived, func(s *scope) bool {
		return slices.ContainsFunc(e.members(s), func(m syntax.Node) bool { return declaredName(m) != "" && declaredName(m) == declaredName(d.decl) })
	})
}

// typed finds a provider whose row names the type of a parameter.
func (in *inputs) typed(p syntax.Node) Input {
	input := Input{Target: p, Name: parameterName(p), Through: "parameter"}
	want := p.One(syntax.PartType)
	for _, s := range slices.Backward(in.scopes) {
		for _, c := range s.family() {
			for _, d := range c.providers {
				if d.row.Matched != "type" || !want.Valid() {
					continue
				}
				if args := d.at.All(syntax.PartArguments); len(args) == 1 && in.same(args[0], want) {
					in.test.assume(d.role)
					input.Provider, input.Shared = in.Identity(args[0]).Decl, d.row.Shared
					return input
				}
			}
		}
	}
	in.gap(p, unsupplied)
	return input
}

func (in *inputs) same(a, b syntax.Node) bool {
	x, y := in.Identity(a), in.Identity(b)
	if x.Outcome == resolve.Definite {
		return y.Outcome == resolve.Definite && x.Decl == y.Decl
	}
	return x.Outcome == resolve.External && y.Outcome == resolve.External && x.Module == y.Module && slices.Equal(x.Members, y.Members)
}

// gives reports whether an annotation passes a value to the test it is on.
func gives(r role) bool {
	return r.row != nil && r.row.By == "annotation" && r.row.Registers == "" && r.row.Matched == "position"
}

// filled lists the parameters that annotations fill by position. The one
// nearest to the function comes first, and those on a class come after.
func (in *inputs) filled(f *found, scopes []*scope) []Input {
	var from []role
	for _, r := range slices.Backward(f.others) {
		if gives(r) {
			from = append(from, r)
		}
	}
	for _, s := range slices.Backward(scopes) {
		for _, c := range slices.Backward(s.family()) {
			for _, r := range slices.Backward(c.gives) {
				from = append(from, r)
			}
		}
	}
	var out []Input
	params := f.body.parameters()
	for _, r := range from {
		switch {
		case r.unknownField("through"):
			in.gap(r.at, "whether an annotation fills a parameter is not known")
			return out
		case r.row.Through != "parameter":
			continue
		case len(params) == 0:
			in.gap(r.at, "an annotation fills a parameter that the test does not have")
			return out
		}
		out = append(out, Input{Target: params[0], Name: parameterName(params[0]), Through: "parameter", Provided: r.row.Provides, Filled: r.at})
		params = params[1:]
	}
	return out
}
