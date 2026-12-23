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
	scopes []*scope // around the test, outermost first
	active []syntax.Node
	ran    map[syntax.Node]bool    // the providers that run without being asked for
	taken  map[syntax.Node][]Input // what each provider takes, which is the same wherever the test asks for it
	test   *Test                   // which relies on what its providers rely on
	gaps   *[]Gap
	noRows bool // rows that are not known may fill any of the parameters
}

// within looks from one of the scopes around the test instead of the innermost.
func (in *inputs) within(s *scope) *inputs {
	out := *in
	if i := slices.Index(in.scopes, s); i >= 0 {
		out.scopes = in.scopes[:i+1]
	}
	return &out
}

func (in *inputs) gap(at syntax.Node, reason string) {
	*in.gaps = append(*in.gaps, Gap{At: at, Reason: reason})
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
			for _, m := range in.members(c.node) {
				if value := valueOf(m); m.Kind() == syntax.Field && value.Valid() {
					out = append(out, Input{Target: m, Name: m.Name(), Through: "field", Provider: value, Shared: m.Has(syntax.IsStatic)})
				}
			}
		}
	}
	return out
}

// lazy lists the names that a suite evaluates on first use. An inner
// definition hides an outer one.
func (in *inputs) lazy() []Input {
	var out []Input
	seen := map[string]bool{}
	for _, s := range slices.Backward(in.scopes) {
		for _, d := range slices.Backward(s.providers) {
			if d.unknownField("through") {
				in.gap(d.decl, "how a provided value reaches the test is not known")
			}
			if d.row.Through != "lazy" {
				continue
			}
			for _, name := range d.names {
				if seen[name] {
					continue
				}
				seen[name] = true
				if d.mark.unsure || len(d.mark.when) > 0 {
					in.gap(d.decl, "a value is provided under a condition")
				}
				out = append(out, Input{Target: d.decl, Name: name, Through: "lazy", Provider: d.body.node, Shared: d.row.Shared, Eager: d.row.When != ""})
			}
		}
	}
	return out
}

// of lists the inputs of the parameters of a function that the framework calls.
// supplied holds those that a row of values fills. They come before a value that
// the framework provides by position.
func (in *inputs) of(c callable, r role, decl syntax.Node, supplied []syntax.Node) []Input {
	var out []Input
	matched := ""
	if r.row != nil && r.row.Through == "parameter" {
		matched = r.row.Matched
	}
	provided := false
	open := slices.ContainsFunc([]string{"through", "matched", "provides"}, r.unknownField)
	for _, p := range c.parameters() {
		if t := parameterType(p); matched == "position" && !provided && r.row.Provides != "" && t.Valid() && is(in.Identity(t), r.row.Provides) {
			provided = true // its type says which one it is
			out = append(out, Input{Target: p, Name: parameterName(p), Through: "parameter", Provided: r.row.Provides})
			continue
		}
		if slices.Contains(supplied, p) {
			continue
		}
		switch {
		case open:
			in.gap(p, "what the framework passes here is not known")
		case matched == "position" && !provided && !in.noRows:
			provided = true
			out = append(out, Input{Target: p, Name: parameterName(p), Through: "parameter", Provided: r.row.Provides})
		case p.One(syntax.PartDefault).Valid():
		case matched == "name" && !in.noRows:
			out = append(out, in.named(p, r, decl))
		case matched == "type" && !in.noRows:
			out = append(out, in.typed(p))
		default:
			in.gap(p, unsupplied)
		}
	}
	return out
}

// named finds the provider with the name of a parameter.
func (in *inputs) named(p syntax.Node, r role, asking syntax.Node) Input {
	input := Input{Target: p, Name: parameterName(p), Through: "parameter"}
	d, reason := in.provider(input.Name, r.row.Searched, asking)
	if reason != "" {
		in.gap(p, reason)
		return input
	}
	in.test.assume(d.role)
	input.Provided, input.Shared = d.row.Provides, d.row.Shared
	if !d.decl.Valid() {
		return input // the framework itself supplies it
	}
	if d.unknownField("shared") {
		in.gap(p, "how long a provided value lives is not known")
	}
	*in.gaps = append(*in.gaps, d.open()...)
	if d.row.Rows != nil || d.unknownField("rows") {
		in.gap(p, "a provider supplies more than one value")
	}
	input.Provider = d.body.node
	if slices.Contains(in.active, d.decl) || len(in.active) > maxProviders {
		in.gap(p, "providers take each other")
		return input
	}
	takes, ok := in.taken[d.decl]
	if !ok {
		inner := in.within(d.scope)
		inner.active, inner.noRows = append(slices.Clip(in.active), d.decl), false
		takes = inner.of(d.body, d.role, d.decl, nil)
		in.taken[d.decl] = takes
	}
	input.Inputs = takes
	return input
}

// provider looks for a name in the places that a row lists, the nearest first.
// A provider never supplies itself, so it can extend one further out.
func (in *inputs) provider(name string, searched []string, asking syntax.Node) (declared, string) {
	for _, where := range searched {
		for _, s := range in.places(where) {
			var match []declared
			for _, d := range s.providers {
				if d.decl != asking && slices.Contains(d.names, name) {
					match = append(match, d)
				}
			}
			switch {
			case len(match) == 0:
				continue
			case len(match) > 1 || match[0].mark.unsure || len(match[0].mark.when) > 0:
				return declared{}, "more than one declaration may supply this parameter"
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

// places lists the scopes that a word or file name in a row stands for.
func (in *inputs) places(where string) []*scope {
	if where != inFile && where != inClass {
		return in.outward(in.scopes[0].node.Tree(), where)
	}
	var out []*scope
	for _, s := range slices.Backward(in.scopes) {
		if s.kind == where {
			out = slices.AppendSeq(out, func(yield func(*scope) bool) {
				for _, c := range slices.Backward(s.family()) {
					if !yield(c) {
						return
					}
				}
			})
		}
	}
	return out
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
