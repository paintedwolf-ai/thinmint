package lifecycle

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxComposed = 8 // annotations that stand on annotations

// role is what one row makes of a declaration or call.
type role struct {
	origin frameworks.Origin

	frameworks []string                 // more than one can have the name
	row        *frameworks.LifecycleRow // with its options applied, nil if no lifecycle row matched
	check      *frameworks.CheckRow
	at         syntax.Node // the call whose arguments the row reads, or a name without any
	id         resolve.Identity
	prints     *Printed
	paramsOnly bool                // all candidate hooks supply inputs only by parameter
	unfit      bool                // the row says only what its alternatives share
	unproven   bool                // whether the runner takes the declaration is open
	unknown    []string            // fields the source does not settle
	chosen     []frameworks.Source // places whose value the options of the row explain
	changed    bool                // an option changes the row, or may
	vague      []string            // fields of the check row that the source does not settle
}

func (r role) unknownField(name string) bool { return slices.Contains(r.unknown, name) }

// follows lists the fields whose unknown value has a consequence of its own
// where it is read.
var follows = strings.Fields("body when each shared instance rows skip_when condition modifies yields order result")

// open says which other fields are not known, and what the engine does not
// follow. Without a gap neither would leave a trace. passed are fields that the
// caller reads itself.
func (r role) open(passed ...string) []Gap {
	var keys []string
	for _, key := range r.unknown {
		if !slices.Contains(follows, key) && !slices.Contains(passed, key) {
			keys = append(keys, key)
		}
	}
	if r.row != nil && r.row.Runs == "one" {
		keys = append(keys, "runs")
	}
	if keys == nil {
		return nil
	}
	slices.Sort(keys)
	return []Gap{{At: r.at, Reason: "what the framework does here is not known: " + strings.Join(keys, ", ")}}
}

func (r role) registers(what string) bool { return r.row != nil && r.row.Registers == what }

// roleOf reads the rows of a name for one call, or for a name that nothing
// calls.
func (e *reader) roleOf(m frameworks.Match, at syntax.Node, id resolve.Identity) role {
	r := role{origin: m.From[0], at: at, id: id}
	for _, o := range m.From {
		if !slices.Contains(r.frameworks, o.Framework) {
			r.frameworks = append(r.frameworks, o.Framework)
		}
	}
	var call frameworks.Call
	relied := func() []resolve.Assumption { return nil }
	if at.Kind() == syntax.Call {
		call, relied = checks.Facts(e.context(), at)
	}
	r.row, r.unknown = m.Lifecycle(call)
	r.paramsOnly = r.registers("hook") && m.ParameterHooks()
	r.check, r.vague = m.Check(call)
	r.chosen, r.changed = m.Chosen(call)
	if r.row == nil && r.check == nil {
		// The arguments fit none of the alternatives, so which one runs is open.
		r.row, r.unknown = m.Lifecycle(frameworks.Call{Count: -1})
		r.unfit = r.row != nil
	}
	return r.assuming(relied()...) // after the rows have asked for what they need
}

func (e *reader) constantText(n syntax.Node) (string, bool) {
	if n.Kind() == syntax.Literal {
		return n.Literal().Value, n.Literal().Complete
	}
	c, ok := e.Constant(n)
	if !ok || c.Literal.Form == "" || !c.Literal.Complete {
		return "", false
	}
	return c.Literal.Value, true
}

// textAt is constantText for a place that a call can leave out.
func (e *reader) textAt(n syntax.Node) (string, bool) {
	if !n.Valid() {
		return "", false
	}
	return e.constantText(n)
}

// provision is a row that applies by a convention, or by the name alone.
type provision struct {
	frameworks.Match
	origin frameworks.Origin
	row    *frameworks.LifecycleRow
}

// provisions lists the rows of a surface that no annotation, base or call leads
// to.
func (e *reader) provisions(surface string) []provision {
	if out, ok := e.byName[surface]; ok {
		return out
	}
	out := []provision{}
	for _, m := range e.Registrations(surface) {
		if row, _ := m.Lifecycle(frameworks.Call{}); row != nil && (row.By == "convention" || row.By == "") {
			out = append(out, provision{m, m.From[0], row})
		}
	}
	e.byName[surface] = out
	return out
}

// roles lists what the annotations and conventions make of a declaration. A
// row bound to a base comes first, since it says the most.
func (e *reader) roles(n syntax.Node, s *scope) []role {
	var bound []role
	rest := e.annotations(n, n)
	for _, r := range e.provisions(surface(n)) {
		bases := boundBases(r.origin.Bind)
		if r.row.Convention == nil || !e.conforms(n, s, r, bases) {
			continue
		}
		match, known := e.project.candidate(n.Tree().Path(), r)
		if !match {
			continue
		}
		made := e.roleOf(r.Match, n, e.evidence(n, s, r, bases))
		if name := r.row.Convention.Escape; name != "" {
			prints, holds := escapes[name](n)
			if holds == no {
				continue
			}
			made.prints, made.unproven = prints, holds == unsettled
		}
		made.unproven = !known || made.unproven || made.unknownField("modifiers")
		if len(bases) > 0 {
			bound = append(bound, made)
		} else {
			rest = append(rest, made)
		}
	}
	return slices.DeleteFunc(append(bound, rest...), func(r role) bool {
		return r.row != nil && slices.ContainsFunc(r.row.Modifiers, func(m string) bool { return !n.Has(syntax.Flag(m)) })
	})
}

// A build can conditionally supply several annotations on one declaration.
// An undecided arm can both register a test and change whether another mark runs.
func (e *reader) annotations(decl, n syntax.Node) []role {
	part := syntax.PartAnnotations
	if n != decl {
		part = syntax.PartItems
	}
	var out []role
	for _, a := range n.All(part) {
		switch a.Kind() {
		case syntax.Annotation:
			out = append(out, e.annotation(a.One(syntax.PartValue), 0)...)
		case syntax.Branch:
			for _, arm := range a.All(syntax.PartArms) {
				active := taken(a, arm, true)
				if active == no {
					continue
				}
				body := arm.One(syntax.PartBody)
				if !body.Valid() || body.Kind() != syntax.Block {
					out = append(out, uncertainAnnotation(a))
					continue
				}
				roles := e.annotations(decl, body)
				if active == unsettled && conditionalRegistration(decl, roles) {
					out = append(out, uncertainAnnotation(a))
				} else {
					out = append(out, roles...)
				}
			}
		default:
			// An opaque declaration modifier can describe a class argument.
			// Inside an annotation branch, an unread item can supply a mark.
			if part == syntax.PartItems || a.Kind() == syntax.Loss {
				out = append(out, uncertainAnnotation(a))
			}
		}
	}
	return out
}

// An unmatched annotation on a data type leaves its scope open. Making the
// annotation conditional adds no evidence of registration. A matching runner
// row or an unread payload still leaves registration in doubt.
func conditionalRegistration(decl syntax.Node, roles []role) bool {
	if decl.Kind() == syntax.Class {
		switch decl.Attr(syntax.AttrForm) {
		case "class", "enum":
			return slices.ContainsFunc(roles, func(r role) bool {
				return r.row != nil || len(r.unknown) != 0
			})
		}
	}
	return len(roles) > 0
}

func uncertainAnnotation(at syntax.Node) role {
	id := resolve.Identity{Outcome: resolve.Unknown, Reason: "the build may change this declaration's annotations"}
	return role{at: at, id: id, unknown: []string{"registers"}}
}

// annotation reads one annotation, through a variable that holds one and
// through the annotations on its own declaration. A role without rows stands
// for a name that nothing explains.
func (e *reader) annotation(value syntax.Node, depth int) []role {
	name := value
	if value.Kind() == syntax.Call {
		name = value.One(syntax.PartCallee)
	}
	if !name.Valid() || depth > maxComposed {
		return nil
	}
	id := e.Identity(name)
	if m, ok := e.Row(surface(value), id); ok {
		if m, ok = m.By("annotation"); ok {
			r := e.roleOf(m, value, id)
			if r.registers("none") {
				// Discard only the resolved mark. Siblings may still register a test.
				if r.unfit || len(r.unknown) != 0 || len(r.id.Assumed) != 0 {
					return []role{{at: name, id: r.id}}
				}
				return nil
			}
			return []role{e.readMark(e.replacing(r))}
		}
	}
	if r, ok := e.ownMark(value, id); ok {
		return []role{r}
	}
	if id.Outcome != resolve.Definite {
		return []role{{at: name, id: id}}
	}
	if held := e.held(id); held.Valid() {
		return e.annotation(held, depth+1)
	}
	if r, ok := e.derived(value, id); ok {
		return []role{r}
	}
	var out []role
	if id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Class && value.Tree().Surface().Rules.NameReplaces == "yes" {
		out = append(out, role{at: name, id: id}) // its code can do anything to the test
	}
	for _, a := range id.Decl.All(syntax.PartAnnotations) {
		if a.Kind() != syntax.Annotation {
			continue
		}
		for _, r := range e.annotation(a.One(syntax.PartValue), depth+1) {
			switch {
			case r.unknownField("composed"):
				out = append(out, role{at: name, id: id})
			case r.row != nil && r.row.Composed:
				out = append(out, r)
			}
		}
	}
	return out
}

// derived reads an annotation of the project whose class extends one that
// registers a test, as with a class that extends the FactAttribute of xUnit. The
// runner takes it too, and what the class changes is not known.
func (e *reader) derived(value syntax.Node, id resolve.Identity) (role, bool) {
	if id.Decl.Kind() != syntax.Class {
		return role{}, false
	}
	_, outside, assumed := e.Lineage(id.Decl)
	for _, b := range outside {
		m, ok := e.Row(surface(id.Decl), b.Identity)
		if ok {
			m, ok = m.By("annotation")
		}
		if !ok {
			continue
		}
		if r := e.roleOf(m, id.Decl, id); r.registers("test") {
			r.at, r.row, r.unproven = value, &frameworks.LifecycleRow{Registers: "test", By: "annotation", Result: string(ResultUnknown)}, true
			return r.assuming(assumed...), true
		}
	}
	return role{}, false
}

// replacing reads what a mark puts a double in place of. The double of an async
// function is another one than the row provides, unless the call says which.
func (e *reader) replacing(r role) role {
	if r.row == nil || r.row.Provides == "" || r.check == nil || r.check.Replaces == nil || r.at.Kind() != syntax.Call || r.changed {
		return r
	}
	name, id := e.replaced(r)
	switch {
	case id.Outcome == resolve.Definite && (id.Decl.Kind() != syntax.Function || !id.Decl.Has(syntax.IsAsync)):
		return r
	case id.Outcome == resolve.External:
		return r.assuming(resolve.Assumption{Reason: ReplacesNoAsync, Name: name, At: r.at})
	}
	row := *r.row
	row.Provides = ""
	r.row, r.unknown = &row, append(slices.Clone(r.unknown), "provides")
	return r
}

// replaced finds what the target of a double names.
func (e *reader) replaced(r role) (string, resolve.Identity) {
	to := r.check.Replaces
	path, object, member := e.only(r.at, r.check.Takes, to.Path), e.only(r.at, r.check.Takes, to.Object), e.only(r.at, r.check.Takes, to.Member)
	if name, ok := e.textAt(path); ok {
		return name, e.Path(r.at, name)
	}
	if name, ok := e.textAt(member); ok && object.Valid() {
		return name, e.Named(e.Identity(object), name)
	}
	return "", resolve.Identity{}
}

// boundBases lists the bases whose members the rows of a table describe.
func boundBases(bind []frameworks.Binding) []string {
	var out []string
	for _, b := range bind {
		if b.Base != "" {
			out = append(out, b.Base)
		}
	}
	return out
}

// evidence is the identity that a convention rests on: that of the parameter
// type or of the base it asks for.
func (e *reader) evidence(n syntax.Node, s *scope, r provision, bases []string) resolve.Identity {
	if r.row.Convention.Parameter != "" {
		return e.Identity(parameterType(n.All(syntax.PartParameters)[0]))
	}
	for _, c := range s.family() {
		for _, b := range c.bases {
			if slices.ContainsFunc(bases, func(name string) bool { return is(b.Identity, name) }) {
				return b.Identity
			}
		}
	}
	return resolve.Identity{}
}

// conforms reports whether the declaration itself meets the convention.
func (e *reader) conforms(n syntax.Node, s *scope, r provision, bases []string) bool {
	c := r.row.Convention
	return c.Fits(r.origin.Name, declaredName(n)) && standsAs(n, s, r, bases) &&
		(c.Parameter == "" || e.takesOnly(n, c.Parameter))
}

func declaredName(n syntax.Node) string {
	if !n.Valid() {
		return ""
	}
	if targets := n.All(syntax.PartTargets); n.Kind() == syntax.Binding && len(targets) == 1 {
		return targets[0].Name()
	}
	return n.Name()
}

// standsAs reports whether the declaration is of the kind the convention asks
// for, in a class that the runner reads.
func standsAs(n syntax.Node, s *scope, r provision, bases []string) bool {
	if in := enclosing(n); !in.Valid() || in.Kind() != syntax.Module && in.Kind() != syntax.Class || inFunctionBody(n) {
		return false // no runner sees what a function declares inside
	}
	c := r.row.Convention
	if slices.ContainsFunc(n.All(syntax.PartMembers), func(m syntax.Node) bool { return slices.Contains(c.Without, m.Name()) }) {
		return false
	}
	switch c.Kind {
	case "class":
		return n.Kind() == syntax.Class && (len(bases) == 0 || s.derives(bases))
	case "field":
		return n.Kind() == syntax.Field || n.Kind() == syntax.Binding
	case "function":
		return n.Kind() == syntax.Function && s.kind != inClass && !n.One(syntax.PartReceiver).Valid()
	}
	if n.Kind() != syntax.Function || s.kind != inClass {
		return false
	}
	if len(bases) > 0 {
		return s.derives(bases)
	}
	return s.suite.registers("suite") && slices.Contains(s.suite.frameworks, r.origin.Framework)
}

func inFiles(name string, globs []string) bool {
	return len(globs) == 0 || slices.ContainsFunc(globs, func(g string) bool {
		ok, err := path.Match(g, path.Base(name))
		return err == nil && ok
	})
}

// takesOnly reports whether a function has one parameter and it has the type.
func (e *reader) takesOnly(n syntax.Node, typ string) bool {
	params := n.All(syntax.PartParameters)
	if len(params) != 1 {
		return false
	}
	t := parameterType(params[0])
	return t.Valid() && is(e.Identity(t), typ)
}

// parameterType is the type of a parameter, or what it points to.
func parameterType(p syntax.Node) syntax.Node {
	t := p.One(syntax.PartType)
	for t.Valid() && t.Attr(syntax.AttrForm) == "pointer" {
		t = only(t.All(syntax.PartArguments))
	}
	return t
}

// is reports whether an identity outside the tree has a full name.
func is(id resolve.Identity, name string) bool {
	inside, ok := id.In(name)
	return ok && len(inside) == 0
}
