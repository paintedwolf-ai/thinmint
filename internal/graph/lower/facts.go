package lower

import (
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// describe names the function an operation ran and what is known of it.
func (c call) describe(op *graph.Operation, fn syntax.Node, s *summary) {
	path := fn.Tree().Path()
	op.Target = path + ":" + strconv.Itoa(fn.Span().Start)
	op.StableTarget = stableName(fn)
	is, known := c.TestCode(fn)
	op.Production, op.MayBeProduction = known && !is, !known
	complete := s.acts == no && !s.open
	op.Total, op.Pure = s.total, complete && len(s.writes) == 0 && len(s.changes) == 0
	op.Unknown = op.Unknown || s.acts == no && s.open
	op.Summary = &graph.Summary{Span: spanOf(fn), Complete: complete}
	op.ResultTypes = c.resultTypes(fn)
	op.Effects = c.effects(fn, s)
	if op.Production {
		op.Membership = c.looksUp(fn)
	}
	if types := declaredResults(fn); len(types) > 0 && !fn.Has(syntax.IsAsync) {
		v := op.Results[0]
		known := c.about[v]
		known.results = types
		c.about[v] = known
		c.typed(v, types[0])
	}
	if e := s.evidence; e != nil {
		op.FailureExits, op.FailureTypes = e.sites, e.types
	}
}

// resultTypes classifies the results that a function declares.
func (c call) resultTypes(fn syntax.Node) []string {
	types := declaredResults(fn)
	out := make([]string, len(types))
	for i, t := range types {
		switch t.Attr(syntax.AttrForm) {
		case "list":
			if c.rules.ScopeTypes == language.Decl {
				out[i] = "slice"
			}
		case "map":
			out[i] = "map"
		case "pointer":
			out[i] = "pointer"
		case "named":
			if id := c.Identity(t.One(syntax.PartName)); id.Outcome == resolve.External {
				out[i] = id.FullName()
				if slices.Contains(c.rules.ImportImplicit.Modules, id.Module) {
					out[i] = strings.Join(id.Members, ".") // as every file writes it
				}
			}
		}
	}
	return out
}

// declaredResults lists the types of the results, one for each.
func declaredResults(fn syntax.Node) []syntax.Node {
	result := fn.One(syntax.PartResult)
	switch {
	case !result.Valid():
		return nil
	case result.Attr(syntax.AttrForm) == "tuple":
		types := result.All(syntax.PartArguments)
		for i, t := range types {
			if t.Kind() == syntax.Parameter { // a result with a name
				types[i] = t.One(syntax.PartType)
			}
		}
		return types
	}
	return []syntax.Node{result}
}

// typed notes the declared type of a value if it is built into the language, or
// a type of the project over one that is. A float has no total order, since NaN
// is on neither side of anything.
func (w *walker) typed(v *graph.Value, t syntax.Node) {
	kinds := w.builtIn(t, 0)
	among := func(words ...string) bool {
		return len(kinds) > 0 && !slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(words, k) })
	}
	known := w.about[v]
	switch {
	case among("text"):
		v.Type, known.ordered = "text", true
	case among("bool"):
		v.Type = "bool"
	case among("integer", "bool"): // a truth value is a number in some languages
		v.Type, known.ordered = "number", true
	case among("integer", "float", "number", "bool"):
		v.Type = "number"
	}
	v.NumberMayBeBool = v.Type == graph.NumberType && slices.Contains(kinds, "bool")
	if t.Valid() && t.Kind() == syntax.Type && !t.Has(syntax.IsNullable) && w.rules.ScopeTypes == language.Decl {
		switch t.Attr(syntax.AttrForm) {
		case "list", "array":
			if args := t.All(syntax.PartArguments); len(args) > 0 {
				known.element = args[0]
			}
		}
	}
	w.about[v] = known
	w.typeTells(v, t)
	if len(kinds) == 0 && t.Valid() && t.Kind() == syntax.Type {
		shape, _ := resolve.UnderlyingType(t, w.Identity)
		if shape.Valid() && shape.Attr(syntax.AttrForm) == "array" {
			n, written := resolve.ArrayBound(shape, w.Constant)
			if !written {
				n = -1
			}
			v.Cardinality = &graph.CardinalityInputs{Sequence: graph.SequenceType{Fixed: true, Length: n}}
		}
	}
}

// typeTells notes the type outside the project that a function declares for v.
func (w *state) typeTells(v *graph.Value, t syntax.Node) {
	if id, ok := outside(w.Lowerer, t); ok {
		known := w.about[v]
		known.declared = &id
		w.about[v] = known
	}
}

// outside is the type that t names, if the project does not declare it.
func outside(l *Lowerer, t syntax.Node) (resolve.Identity, bool) {
	if t.Valid() && t.Kind() == syntax.Type {
		if form := t.Attr(syntax.AttrForm); form != "" && form != "named" || t.Has(syntax.IsNullable) {
			return resolve.Identity{}, false
		}
		t = t.One(syntax.PartName)
	}
	if !t.Valid() {
		return resolve.Identity{}, false
	}
	id := l.Identity(t)
	return id, id.Outcome == resolve.External
}

// mayDiffer says that a double may answer a call of a function of the project,
// so that what the function declares does not hold for what the call gives.
func mayDiffer(w *state, n syntax.Node) bool {
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if b := w.Identity(callee).Binding; b != (resolve.Binding{}) && len(w.standing.in[w.slotOf(b)]) > 0 {
		return true
	}
	if !w.replaced {
		return false
	}
	fns, _, _ := w.Functions(callee)
	return len(fns) > 0
}

// ofLanguage is the type of a value that the language itself has, whose methods
// the project cannot change.
func (w *knowledge) ofLanguage(v *graph.Value) (resolve.Identity, bool) {
	known := w.about[v]
	rules := w.rules
	if v == nil || v.Unknown {
		return resolve.Identity{}, false
	}
	if known.declared != nil {
		return *known.declared, slices.Contains(rules.ImportImplicit.Modules, known.declared.Module)
	}
	if known.literal == nil {
		return resolve.Identity{}, false
	}
	var out resolve.Identity
	for name, kinds := range rules.ValueTypes {
		module, member, inside := strings.Cut(name, ".")
		if !inside || !slices.Equal(kinds, []string{known.literal.Form}) || !slices.Contains(rules.ImportImplicit.Modules, module) {
			continue
		}
		if out.Module != "" {
			return resolve.Identity{}, false // it may have either type
		}
		out = resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{member}}
	}
	return out, out.Module != ""
}

// builtIn is what the values of a named type are, in the words of the language
// rules.
func (l *Lowerer) builtIn(t syntax.Node, depth int) []string {
	if !t.Valid() || depth > maxDepth || t.Has(syntax.IsNullable) {
		return nil
	}
	if form := t.Attr(syntax.AttrForm); t.Kind() == syntax.Type && form != "" && form != "named" {
		return nil
	}
	name := t
	if t.Kind() == syntax.Type {
		name = t.One(syntax.PartName)
	}
	if !name.Valid() {
		return nil
	}
	id := l.Identity(name)
	if id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class {
		return l.builtIn(id.Decl.One(syntax.PartUnderlying), depth+1)
	}
	return name.Tree().Surface().Rules.ValueTypes[id.FullName()]
}

// production says that a function is certainly not part of the test code.
func (l *Lowerer) production(fn syntax.Node) bool {
	is, known := l.TestCode(fn)
	return known && !is
}

// runtimeAssertion separates checks of the test from guards that can throw
// in a library. Even a definite library member can have an unsettled test role.
func (l *Lowerer) runtimeAssertion(fn syntax.Node) verdict {
	is, known := l.TestCode(fn)
	if known && !is {
		return yes
	}
	if !known {
		switch l.LibraryMember(fn) {
		case resolve.PossibleLibrary, resolve.DefiniteLibrary:
			return perhaps
		}
	}
	return no
}

const sharedAssertion = "an assertion that may be a library guard or a test check"

// stableName identifies a function when the lines around it move: by what it is
// in, its name, how many parameters it takes, and which of several like it.
func stableName(fn syntax.Node) string {
	name := fn.Tree().Path()
	for n := fn.Parent(); n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Class || n.Kind() == syntax.Function {
			name += "#" + n.Name()
		}
	}
	count := len(fn.All(syntax.PartParameters))
	name += "#" + fn.Name() + "/" + strconv.Itoa(count)
	before := 0
	for _, x := range fn.Parent().Children() {
		if x == fn {
			break
		}
		if x.Kind() == syntax.Function && x.Name() == fn.Name() && len(x.All(syntax.PartParameters)) == count {
			before++
		}
	}
	if before > 0 {
		name += "#" + strconv.Itoa(before+1)
	}
	return name
}

// skipped says whether the test is skipped: if every path is, or perhaps if
// some path is.
func (w *state) skipped() verdict {
	if slices.ContainsFunc(w.test.Cost.Limits, graph.StopsReading) {
		return perhaps
	}
	some, every := false, len(w.test.Paths) > 0
	for _, p := range w.test.Paths {
		skips := slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool { return e.Kind == bySkip && !e.Caught })
		some, every = some || skips, every && skips && !p.Unknown
	}
	switch {
	case every:
		return yes
	case some:
		return perhaps
	}
	return no
}

// recordReturn recognizes a variable-length list only when its elements
// agree with a direct scalar declaration. A literal type may permit just one
// value even when its underlying primitive admits many.
func (c call) recordReturn(op *graph.Operation, value *graph.Value) {
	op.Returned = value
	if value == nil || value.Kind != collectionKind || value.Name != "list" || len(value.Args) == 0 || len(op.ResultTypes) != 1 {
		return
	}
	types := c.about[op.Results[0]].results
	if len(types) != 1 || c.rules.ScopeTypes != language.Value {
		return
	}
	t := types[0]
	if !t.Valid() || t.Kind() != syntax.Type || t.Has(syntax.IsNullable) {
		return
	}
	switch t.Attr(syntax.AttrForm) {
	case "named":
		id, ok := outside(c.Lowerer, t)
		if !ok || len(id.Assumed) != 0 || !slices.Contains(c.rules.ImportImplicit.Modules, id.Module) || !slices.Equal(c.rules.ValueTypes[id.FullName()], []string{"list"}) {
			return
		}
	case "list":
	default:
		return
	}
	args := t.All(syntax.PartArguments)
	if len(args) != 1 || args[0].Kind() != syntax.Type || args[0].Attr(syntax.AttrForm) != "named" || args[0].Has(syntax.IsNullable) {
		return
	}
	// Primitive words are stored unqualified in value.types, but resolve
	// through the implicit module like other names outside the project.
	id, ok := outside(c.Lowerer, args[0])
	if !ok || len(id.Assumed) != 0 || len(id.Members) != 1 || !slices.Contains(c.rules.ImportImplicit.Modules, id.Module) {
		return
	}
	kinds := c.rules.ValueTypes[id.Members[0]]
	if len(kinds) != 1 || !slices.Contains([]string{graph.TextType, graph.BoolType, graph.NumberType}, kinds[0]) {
		return
	}
	for _, item := range value.Args {
		if item == nil || item.Unknown || item.Kind != kinds[0] {
			return
		}
	}
	op.ResultTypes[0] = "slice"
}
