package resolve

import (
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// The names of a language whose classes are open and whose files load each other.
// A bare name is a local, or a message to the current object, or a constant.

const (
	otherObject = "the block runs on another object"
	sameObject  = "the block runs on the same object"
	mainObject  = "the object that the file itself runs on"
	byIncluder  = "the class that takes in the module decides it"
	ownMembers  = "an object of this name has members of its own"
	mayRefine   = "the file asks for changed members, and one has this name"
)

// capital reports whether a name is a constant. The grammar of such a language
// tells constants from other names by their first letter.
func capital(name string) bool {
	first, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(first)
}

// gives reports whether naming a member runs it, so that the expression is what
// the function gives and not the function.
func gives(f *file, n syntax.Node, id Identity) bool {
	if f.rules.MemberAccessor != language.Any || id.Outcome == Definite && id.Decl.Kind() != syntax.Function {
		return false
	}
	return !capital(lastName(n))
}

// around is the object that code at a node runs on.
type around struct {
	class  syntax.Node // not Valid for the object of the file, or one that is not known
	static bool
	other  bool // a block that runs on an object that is not known
	assume []Assumption
}

func (a around) identity() Identity {
	switch {
	case a.other:
		return unknown(otherObject)
	case !a.class.Valid():
		return unknown(mainObject)
	}
	return Identity{Outcome: Definite, Decl: a.class, from: current, itself: a.static, Assumed: a.assume}
}

func (q *query) around(f *file, n syntax.Node) around {
	var a around
	ran := false
	for from, s := n, n.Parent(); s.Valid(); from, s = s, s.Parent() {
		switch s.Kind() {
		case syntax.Function:
			if !ran {
				a.static = s.Has(syntax.IsStatic)
			}
			ran = true
		case syntax.Lambda:
			if ran {
				a.other = true // the methods of a class that a block makes
				return a
			}
			switch q.runsOn(f, s) {
			case language.No:
				a.other = true
			case language.Any:
				a.assume = append(a.assume, Assumption{Reason: sameObject, At: s})
			}
		case syntax.Class:
			if from != n && slices.Contains(s.All(syntax.PartBases), from) || slices.Contains(s.All(syntax.PartExtends), from) {
				continue
			}
			if s.Attr(syntax.AttrForm) == "extension" {
				if !f.isSelf(s.One(syntax.PartExtends).One(syntax.PartName)) {
					a.other = true
					return a
				}
				a.static = true
				continue
			}
			a.class = s
			a.static = a.static || !ran
			return a
		}
	}
	return a
}

// runsOn tells whether a block runs on the object around it: yes, no, or any
// if what takes the block is not known.
func (q *query) runsOn(f *file, block syntax.Node) language.Choice {
	call := block.Parent()
	if call.Kind() != syntax.Call || call.One(syntax.PartBlock) != block {
		return language.Yes
	}
	callee := call.One(syntax.PartCallee)
	name := lastName(callee)
	if slices.Contains(f.rules.MemberRebinds, name) {
		return language.No
	}
	if name == f.rules.Construct.Member && callee.Kind() == syntax.Member {
		if of := q.identity(callee.One(syntax.PartObject)); of.Outcome == External && slices.Contains(f.rules.Construct.Classes, of.FullName()) {
			return language.No
		}
	}
	id := q.identity(callee)
	switch {
	case id.Outcome == External && callee.Kind() == syntax.Name && len(id.Assumed) == 0:
		return language.Yes
	case id.Outcome != Definite || id.Decl.Kind() != syntax.Function:
		return language.Any
	}
	return q.takesBlock(id.Decl)
}

// takesBlock tells what a function of the tree does with the block of a call.
func (q *query) takesBlock(fn syntax.Node) language.Choice {
	rules := q.fileOf(fn).rules
	var rebinds func(syntax.Node) bool
	rebinds = func(n syntax.Node) bool {
		return n.Kind() == syntax.Call && slices.Contains(rules.MemberRebinds, lastName(n.One(syntax.PartCallee))) || slices.ContainsFunc(n.Children(), rebinds)
	}
	if body := fn.One(syntax.PartBody); body.Valid() && rebinds(body) {
		return language.No
	}
	if slices.ContainsFunc(fn.All(syntax.PartParameters), func(p syntax.Node) bool { return p.Attr(syntax.AttrBy) == "name" }) {
		return language.Any // it can pass the block on
	}
	return language.Yes
}

// open resolves a bare name.
func (q *query) open(a asking) Identity {
	f := a.file
	if a.at.Attr(syntax.AttrSpace) == "instance" {
		return q.held(a)
	}
	if capital(a.name) && a.role != functionSpace {
		return q.constant(a)
	}
	if a.role != functionSpace {
		if d := f.ownValue(a); d != nil {
			return q.declared(f, d)
		}
		if id, ok := q.lookup(a); ok && id.Outcome != External {
			return id
		}
	}
	return q.toSelf(f, a.name, a.at)
}

// ownValue is the local that a place is part of the value of. Such a language
// has the local from its name on.
func (f *file) ownValue(a asking) *decl {
	for n := a.at.Parent(); n.Valid() && n.Kind() != syntax.Function && n.Kind() != syntax.Class; n = n.Parent() {
		if n.Kind() != syntax.Binding {
			continue
		}
		for _, t := range n.All(syntax.PartTargets) {
			if d := f.said[t]; d != nil && d.name == a.name && !within(a.at, t) {
				return d
			}
		}
	}
	return nil
}

// toSelf resolves a message to the object that the code runs on. Every object
// also has the functions that files declare outside of classes.
func (q *query) toSelf(f *file, name string, at syntax.Node) Identity {
	if id, ok := q.inBlocks(f, name, at); ok {
		return id
	}
	me := q.around(f, at)
	var doubt []Assumption
	if me.class.Valid() && !me.other {
		id := q.opened(q.sided(me.class, me.static), name, at)
		if id.Outcome != Unknown || id.Reason != absent && id.Reason != fromBase && id.Reason != unsure {
			return id.assuming(me.assume)
		}
		if id.Reason == fromBase {
			doubt = append(doubt, Assumption{Reason: "a base that is not known in full does not declare it", Name: name, At: me.class})
		}
		if len(id.Candidates) > 0 {
			return id
		}
	}
	id := q.fromRoot(f, name, at)
	if id.Outcome == Definite {
		if me.other {
			return unknown(otherObject, id.Decl)
		}
		if me.class.Valid() && me.class.Attr(syntax.AttrForm) == "namespace" && !me.static {
			doubt = append(doubt, Assumption{Reason: "the class that takes in the module does not declare it", Name: name, At: me.class})
		}
		return id.assuming(append(doubt, me.assume...))
	}
	return id.assuming(doubt)
}

// inBlocks finds a function that a block around the place declares.
func (q *query) inBlocks(f *file, name string, at syntax.Node) (Identity, bool) {
	for n := at.Parent(); n.Valid() && n.Kind() != syntax.Class; n = n.Parent() {
		if n.Kind() != syntax.Lambda {
			continue
		}
		if own := f.scopes[n]; own != nil {
			ds := slices.DeleteFunc(slices.Clone(own.names[name]), func(d *decl) bool { return d.kind != function })
			if kept, assumed, _ := q.arrive(f, ds, at); len(kept) > 0 {
				id := q.pick(kept, asking{file: f, name: name, at: at, role: functionSpace})
				return id.assuming(assumed).assuming([]Assumption{{Reason: "the block makes the members of the object that the code runs on", Name: name, At: n}}), true
			}
		}
	}
	return Identity{}, false
}

// fromRoot finds a function that a file declares outside of classes, or one
// that every file sees.
func (q *query) fromRoot(f *file, name string, at syntax.Node) Identity {
	kept, assumed, gone := q.arrive(f, q.outOfClasses(name, func(d *decl) bool { return messages(d) }), at)
	if len(kept) > 0 {
		return q.pick(kept, asking{file: f, name: name, at: at, role: functionSpace}).assuming(assumed)
	}
	if id, ok := q.implicit(f, name); ok {
		return id
	}
	if gone {
		return unknown(unset)
	}
	return unknown(undeclared)
}

// messages reports whether a declaration answers a call, and not a constant.
func messages(d *decl) bool {
	switch d.kind {
	case function, alias, reworks, removal:
		return true
	}
	return d.kind == field && d.node.Kind() == syntax.Literal
}

func constants(d *decl) bool {
	return (d.kind == class || d.kind == constant || d.kind == field && d.node.Kind() != syntax.Literal || d.kind == variable) && capital(d.name)
}

// outOfClasses lists what files declare for a name outside of classes.
func (q *query) outOfClasses(name string, holds func(*decl) bool) []*decl {
	var out []*decl
	for _, p := range q.top.parts {
		if !p.file.reopens() {
			continue
		}
		if own := p.file.scopes[p.node]; own != nil {
			for _, d := range own.names[name] {
				if holds(d) {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

// declares lists what the parts of a class declare for a name.
func (q *query) declares(s step, name string, holds func(*decl) bool) []*decl {
	var out []*decl
	for _, p := range s.parts {
		if own := p.file.scopes[p.node]; own != nil {
			for _, d := range own.names[name] {
				if holds(d) && (constants(d) || d.both || p.file.static(d) == s.static) {
					out = append(out, d)
				}
			}
		}
	}
	if !s.static {
		return out
	}
	for _, a := range q.added(s.parts) {
		if own := a.file.scopes[a.node]; own != nil {
			for _, d := range own.names[name] {
				if holds(d) {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

// opened finds a member along a lineage whose classes several places can open.
func (q *query) opened(steps []step, name string, at syntax.Node) Identity {
	f, holds := q.fileOf(at), messages
	if capital(name) {
		holds = constants
	}
	for i, s := range steps {
		if len(s.parts) == 0 {
			if id, ok := q.listed(f, s.base, name); ok {
				return id
			}
			id := unknown(fromBase)
			for _, later := range steps[i+1:] {
				for _, d := range q.declares(later, name, holds) {
					id.Candidates = append(id.Candidates, d.node)
				}
			}
			return id
		}
		if kept, assumed, _ := q.arrive(f, q.declares(s, name, holds), at); len(kept) > 0 {
			return q.pick(kept, asking{file: f, name: name, at: at, role: anySpace}).assuming(assumed)
		}
	}
	if slices.ContainsFunc(steps, func(s step) bool {
		return slices.ContainsFunc(f.rules.MemberDynamic, func(any string) bool { return len(q.declares(s, any, messages)) > 0 })
	}) {
		return unknown(unsure)
	}
	return unknown(absent)
}

// constant finds a constant: in the classes around the place, then in the bases
// of the innermost, and then outside of classes.
func (q *query) constant(a asking) Identity {
	f := a.file
	var inner syntax.Node
	for from, s := a.at, a.at.Parent(); s.Valid(); from, s = s, s.Parent() {
		if s.Kind() != syntax.Class || slices.Contains(s.All(syntax.PartBases), from) || slices.Contains(s.All(syntax.PartExtends), from) || s.Attr(syntax.AttrForm) == "extension" {
			continue
		}
		if !inner.Valid() {
			inner = s
		}
		own := step{parts: q.partsOf(s)}
		if kept, assumed, _ := q.arrive(f, q.declares(own, a.name, constants), a.at); len(kept) > 0 {
			return q.pick(kept, a).assuming(assumed)
		}
	}
	var doubt []Assumption
	if inner.Valid() {
		switch id := q.opened(q.lineage(inner), a.name, a.at); {
		case id.Outcome != Unknown || len(id.Candidates) > 0:
			return id
		case id.Reason == fromBase:
			doubt = []Assumption{{Reason: "a base that is not known in full does not declare it", Name: a.name, At: inner}}
		}
	}
	return q.topmost(f, a.at, a.name).assuming(doubt)
}

// topmost is a constant outside of classes.
func (q *query) topmost(f *file, at syntax.Node, name string) Identity {
	kept, assumed, gone := q.arrive(f, q.outOfClasses(name, constants), at)
	known, ambient := q.implicit(f, name)
	switch {
	case len(kept) > 0 && len(assumed) > 0 && assumed[0].Reason == isLoaded && (ambient || q.misplaced(f, kept[0])):
		if ambient {
			return known
		}
		return unknown(elsewhere, kept[0].node)
	case len(kept) > 0:
		return q.pick(kept, asking{file: f, name: name, at: at, role: anySpace}).assuming(assumed)
	case ambient:
		return known
	case gone:
		return unknown(unset)
	case len(q.unread) > 0 && q.unreadFor(f, []string{name}):
		return unknown(unloaded)
	}
	return unknown(undeclared)
}

// held finds a variable of the current object. All classes of its lineage share
// it, so the outermost that gives it a value declares it.
func (q *query) held(a asking) Identity {
	me := q.around(a.file, a.at)
	if me.other {
		return unknown(otherObject)
	}
	if !me.class.Valid() {
		id, _ := q.lookup(a)
		return id
	}
	shared := len(a.name) > 1 && a.name[:2] == "@@" // the class and its objects have it in common
	for _, s := range slices.Backward(q.sided(me.class, me.static)) {
		var ds []*decl
		mixed := false
		for _, p := range s.parts {
			own := p.file.scopes[p.node]
			if own == nil {
				continue
			}
			for _, d := range own.names[a.name] {
				if !d.holdsValue() {
					continue
				}
				if shared || p.file.staticAt(d.said) == me.static {
					ds = append(ds, d)
				} else {
					mixed = true
				}
			}
		}
		if len(ds) > 0 && mixed {
			return unknown("the class and its objects have a variable of this name")
		}
		if len(ds) > 0 {
			return q.pick(ds, a).assuming(me.assume)
		}
	}
	return unknown(undeclared)
}

// message resolves object.name.
func (q *query) message(f *file, n, object syntax.Node, name string) Identity {
	switch {
	case f.isSelf(object):
		return q.toSelf(f, name, n)
	case f.singles[lastName(object)]:
		return unknown(ownMembers)
	case f.refines && q.refined[name]:
		return unknown(mayRefine)
	}
	of := q.holder(object)
	id := q.memberOf(of, name, memberRole(n), n)
	if by := f.rules.Construct; name == by.Member && of.itself && of.Outcome == Definite && id.Outcome == Unknown && (id.Reason == absent || id.Reason == fromBase && len(id.Candidates) == 0) {
		made := Identity{Outcome: External, Members: append(slices.Clone(f.splitName(by.Classes[0])), name), style: f.style()}
		if id.Reason == fromBase {
			made.Assumed = []Assumption{{Reason: "a base that is not known in full does not declare it", Name: name, At: object}}
		}
		return made
	}
	return id
}

// created is the type of the object that a class makes.
func (q typing) created(f *file, n syntax.Node) Identity {
	of := q.holder(n.One(syntax.PartObject))
	switch {
	case of.Outcome == Unknown, !of.itself, slices.Contains(f.rules.Construct.Classes, of.FullName()) && of.Outcome == External:
		return unknown(untyped)
	case of.Outcome == Definite && q.identity(n).Outcome != External:
		return unknown(untyped) // the class makes its objects in a way of its own
	}
	id := q.instance(f, of)
	id.itself = false
	return id
}

// above is the function that super runs: the next one of the same name.
func (q *query) above(f *file, n syntax.Node) Identity {
	fn := n.Parent()
	for fn.Valid() && fn.Kind() != syntax.Function {
		fn = fn.Parent()
	}
	me := q.around(f, n)
	switch {
	case !fn.Valid() || me.other || !me.class.Valid():
		return unknown(otherObject)
	case me.class.Attr(syntax.AttrForm) == "namespace" && !me.static:
		return unknown(byIncluder)
	}
	steps := q.sided(me.class, me.static)
	i := slices.IndexFunc(steps, func(s step) bool { return s.static == me.static && s.has(me.class) })
	return q.opened(steps[i+1:], fn.Name(), n).assuming(me.assume)
}
