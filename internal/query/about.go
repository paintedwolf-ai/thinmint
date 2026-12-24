package query

import (
	"slices"
	"strings"
)

// aboutScopes name what a rule's conclusion depends on. Missing evidence about
// anything else leaves the conclusion alone.
var aboutScopes = []string{"check", "checks", "result"}

// owner names the Test whose unknowns can hide members of a collection. The
// zero owner is unestablished. Inside a predicate body a parameter that is not
// a Test stands for whatever owns the caller's argument, marked derived.
type owner struct {
	known, derived bool
	root           string // scope root when slot < 0
	slot           int
	path           string // dotted fields below the root or slot
}

func (o owner) label() string {
	if o.path == "" {
		return o.root
	}
	return o.root + "." + o.path
}

// ownerFrame types the variables visible at one point of a rule or predicate
// and records which Test owns each of them. Copies are independent, so a
// quantifier binding cannot leak into a sibling.
type ownerFrame struct {
	reg    Registry
	roots  map[string]string // nil inside a predicate
	types  [8]string
	owners [8]owner
	places [8]place
	made   *int // how many variables have a number
}

// walk resolves a reference to its type, its owner, and the type that holds
// its last field.
func (f *ownerFrame) walk(ref *expression) (typ, holder string, own owner) {
	if ref.slot >= 0 {
		typ, own = f.types[ref.slot], f.owners[ref.slot]
	} else {
		typ = f.roots[ref.name]
		if f.roots["test"] == "Test" {
			own = owner{known: true, root: "test", slot: -1}
		}
	}
	for i := 0; ; i++ {
		if typ == "Test" {
			own = canonical(owner{known: true, root: ref.name, slot: ref.slot, path: strings.Join(ref.fields[:i], ".")})
		}
		if i == len(ref.fields) {
			return typ, holder, own
		}
		holder, typ = typ, f.reg.Fields[typ][ref.fields[i]]
	}
}

// canonical identifies change.before and change.after with the scope roots
// that hold the same nodes.
func canonical(o owner) owner {
	if o.slot < 0 && o.root == "change" && (o.path == "before" || o.path == "after") {
		o.root, o.path = o.path, ""
	}
	if o.slot >= 0 {
		o.root = "" // variable spelling does not distinguish owners
	}
	return o
}

func (f *ownerFrame) bind(e *expression) ownerFrame {
	next := *f
	typ, holder, own := f.walk(e.args[0])
	next.types[e.slot] = strings.TrimPrefix(typ, "[]")
	if holder == "Change" {
		own = owner{}
	}
	next.owners[e.slot] = own
	*f.made++
	next.places[e.slot] = place{variable: *f.made}
	return next
}

// universal is a conclusion about every check in a collection, which a check
// hidden behind an unknown could refute. The host marks other collections
// incomplete on the node that owns them, so quantifiers already withhold.
type universal struct {
	op, collection string
	owner          owner
	span           Span   // where the rule, or the calling predicate, relies on it
	via            string // predicate that states it, when reached through a call
	element        int    // the variable that stands for a check
	ways           []way  // how a check can refute it
	apart          string // a value that a guard is about, and this is not
}

type universalKey struct {
	predicate string
	negated   bool
}

// requireCompleteness rejects a rule that draws a conclusion about every check
// without requiring the Test that owns them to be complete.
func (c *compiler) requireCompleteness(roots map[string]string, r Rule, sel *expression) {
	outer := ownerFrame{reg: c.reg, roots: roots, made: &c.variables}
	inner := outer.bind(sel)
	for _, u := range c.universals(&inner, sel.args[1], false) {
		onTest := roots["test"] == "Test" && u.owner == owner{known: true, root: "test", slot: -1}
		if onTest && r.About == "checks" {
			continue
		}
		what := u.op + " over " + u.collection
		if u.via != "" {
			what += " in " + u.via
		}
		switch {
		case u.apart != "":
			panic(issue{u.span, what + " is not shown to ask only about " + u.apart + ", use about: checks"})
		case !u.owner.known:
			panic(issue{u.span, what + " has no Test to require complete"})
		case !onTest:
			panic(issue{u.span, what + " requires complete: " + u.owner.label()})
		case r.About != "":
			panic(issue{u.span, what + " cannot be guarded by about: " + r.About + ", use about: checks"})
		default:
			panic(issue{u.span, what + " requires about: checks"})
		}
	}
}

// An existential claim has a matching member as its witness. Negated
// every does not require a witness because it holds on an empty collection.
func existential(op string, negated bool) bool {
	return op == "exists" && !negated || op == "none" && negated
}

// universals lists the conclusions in e that rely on having seen every check
// and that no enclosing conjunction already guards.
func (c *compiler) universals(f *ownerFrame, e *expression, negated bool) []universal {
	var out []universal
	add := func(found ...universal) {
		for _, u := range found {
			same := func(v universal) bool {
				return v.op == u.op && v.collection == u.collection && v.owner == u.owner && v.span == u.span && v.element == u.element
			}
			if !slices.ContainsFunc(out, same) {
				out = append(out, u)
			}
		}
	}
	switch e.op {
	case "all", "any":
		var guards []owner
		type valueGuard struct {
			owner
			place
			name string
		}
		var values []valueGuard
		for _, a := range e.args {
			add(c.universals(f, a, negated)...)
			if e.op == "all" && !negated && a.op == "complete" {
				_, _, own := f.walk(a.args[0])
				if a.name == "result" {
					values = append(values, valueGuard{own, f.place(a.args[0]), refName(a.args[0])})
				} else {
					guards = append(guards, own)
				}
			}
		}
		out = slices.DeleteFunc(out, func(u universal) bool {
			return u.owner.known && (slices.Contains(guards, u.owner) || slices.ContainsFunc(values, func(g valueGuard) bool {
				return g.owner == u.owner && u.asksAbout(g.place)
			}))
		})
		for i := range out {
			for _, g := range values {
				if g.owner == out[i].owner {
					out[i].apart = g.name
				}
			}
		}
	case "not":
		return c.universals(f, e.args[0], !negated)
	case "compare":
		for _, a := range e.args {
			if a.op == "count" {
				add(c.universals(f, a, false)...)
			}
		}
	case "exists", "none", "every", "count":
		_, holder, own := f.walk(e.args[0])
		inner := f.bind(e)
		if !existential(e.op, negated) {
			op := e.op
			if negated {
				op = "negated " + op
			}
			for _, u := range hidden(universal{op: op, owner: own, span: e.span}, holder, e.args[0]) {
				u.element, u.ways = inner.places[e.slot].variable, c.ways(&inner, e.args[1], e.op == "every" && !negated)
				add(u)
			}
		}
		if e.op == "count" {
			// A comparison can bound a count from either side.
			add(c.universals(&inner, e.args[1], true)...)
			negated = false
		} else if e.op == "none" {
			negated = !negated
		}
		add(c.universals(&inner, e.args[1], negated)...)
	case "call":
		var arguments []place
		for _, a := range e.args {
			arguments = append(arguments, f.place(a))
		}
		for _, u := range c.predicateUniversals(e.name, negated) {
			if u.via == "" {
				u.via = e.name
			}
			u.span = e.span
			if u.owner.known && u.owner.slot >= 0 {
				u.owner = f.argumentOwner(u.owner, e.args[u.owner.slot])
			}
			u.ways = given(u.ways, arguments)
			add(u)
		}
	}
	return out
}

// predicateUniversals analyzes a predicate body once per polarity, with owners
// expressed over its parameters.
func (c *compiler) predicateUniversals(name string, negated bool) []universal {
	key := universalKey{name, negated}
	if found, ok := c.hidden[key]; ok {
		return found
	}
	c.hidden[key] = nil // a cycle is reported by checkDAG
	body := c.plan.predicates[name]
	if body == nil {
		return nil
	}
	f := ownerFrame{reg: c.reg, made: &c.variables}
	for i, typ := range c.signatures[name] {
		f.types[i] = typ
		f.owners[i] = owner{known: true, derived: true, slot: i}
		f.places[i] = place{variable: -i - 1}
	}
	c.hidden[key] = c.universals(&f, body, negated)
	return c.hidden[key]
}

// argumentOwner restates an owner expressed over a predicate parameter in
// terms of the caller's argument.
func (f *ownerFrame) argumentOwner(o owner, arg *expression) owner {
	if o.derived {
		_, _, own := f.walk(arg)
		return own
	}
	ref := *arg
	if o.path != "" {
		ref.fields = append(slices.Clone(arg.fields), strings.Split(o.path, ".")...)
	}
	_, _, own := f.walk(&ref)
	return own
}

// hidden reports which Tests can conceal checks from holder's collection.
func hidden(u universal, holder string, from *expression) []universal {
	if len(from.fields) == 0 {
		return nil
	}
	field := from.fields[len(from.fields)-1]
	u.collection = holder + "." + field
	switch {
	case holder == "Change":
		// Either incomplete side can hide a difference.
		before, after := u, u
		before.owner = owner{known: true, root: "before", slot: -1}
		after.owner = owner{known: true, root: "after", slot: -1}
		return []universal{before, after}
	case holder == "Exit" && field == "handler_checks":
		return []universal{u}
	case field != "checks":
		return nil
	case slices.Contains([]string{"Test", "Path", "Region", "Loop"}, holder):
		return []universal{u}
	}
	return nil
}

// aboutGuard compiles a rule's `about` scope against its selected subject.
func (b *binder) aboutGuard(at *syntax, scope string, sel *expression, typ string) *expression {
	if b.root["test"] != "Test" {
		at.fail("about %q requires a scope with test: Test", scope)
	}
	target := &expression{op: "ref", span: at.Span, name: "test", slot: -1}
	if scope != "checks" {
		target = &expression{op: "ref", span: at.Span, name: sel.name, slot: sel.slot}
	}
	switch {
	case scope == "check" && typ != "Check":
		at.fail("about %q requires Check subject, got %s", scope, typ)
	case scope == "result" && typ == "Observation":
		target.fields = []string{"result"}
	case scope == "result" && typ != "Value":
		at.fail("about %q requires Value or Observation subject, got %s", scope, typ)
	}
	return b.completeness(at, scope, target)
}

// completeness builds the guard behind `about` and `complete`. The body runs in
// its own frame with the target in slot 0. It never consults an author-defined
// predicate, and a failed obligation evaluates to unknown rather than false.
func (b *binder) completeness(at *syntax, scope string, target *expression) *expression {
	node := func(op, name string, args ...*expression) *expression {
		return &expression{op: op, name: name, span: at.Span, args: args}
	}
	ref := func(slot int, fields ...string) *expression {
		return &expression{op: "ref", name: "$" + scope, span: at.Span, slot: slot, fields: fields}
	}
	over := func(op string, slot int, from, where *expression) *expression {
		return &expression{op: op, name: "$" + scope, span: at.Span, slot: slot, args: []*expression{from, where}}
	}
	fact := func(name string, args ...*expression) *expression {
		if b.c.reg.Facts[name] == nil {
			at.fail("completeness scope %q requires fact %s in the registry", scope, name)
		}
		return node("fact", name, args...)
	}
	const unknown, member = 1, 2
	extent := func(name string) *expression {
		return fact("unknown_extent", ref(unknown), node("substitute", name))
	}
	unknowns := ref(-1, "unknowns")
	unknowns.name = "test"
	var blocks *expression
	switch scope {
	case "checks":
		unknowns = ref(0, "unknowns")
		// The narrow extents add no condition. They let the cause name the unknown
		// and not just the value it touches.
		narrow := node("any", "", extent("call"), extent("variable"))
		memberCheck := node("not", "", fact("testing_handle", ref(member)))
		if b.c.reg.Facts["literal"] != nil {
			memberCheck = node("all", "", memberCheck, node("not", "", fact("literal", ref(member))))
		}
		blocks = node("any", "", extent("construct"), extent("declaration"), node("all", "", narrow,
			over("exists", member, ref(unknown, "reach"), memberCheck)))
	case "check":
		blocks = node("any", "", extent("construct"), extent("declaration"),
			over("exists", member, ref(0, "operands"), fact("unknown_reaches", ref(unknown), ref(member))))
	case "result":
		blocks = fact("unknown_reaches", ref(unknown), ref(0))
	}
	return node("complete", scope, target, over("none", unknown, unknowns, blocks))
}
