package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// double is something that a test puts in the place of something else. While it
// stands there, whoever reads the binding gets its value.
type double struct {
	made   *graph.Operation // the call that made it
	start  boundary         // the first installation
	at     *slot            // the binding, or nil for a double that replaces nothing
	value  *graph.Value     // what stands there
	first  *graph.Value     // what stood there when it was made
	before *slot            // pending restoration on each path
	owner  *graph.Value     // object whose member was replaced, including a module namespace
	by     *graph.Value     // the object it was made through, which can end it
	during string
	away   string    // the full name of what it replaces, if that is outside the project
	module bool      // a member of an imported namespace outside the project
	scope  bool      // it replaces nothing and ends what was made through it
	within []*double // those
}

// A boundary counts operations in a single test, independent of source order.
type boundary struct {
	test *graph.Test
	at   int
}

// standing knows the doubles of a test and the bindings they were put in.
type standing struct {
	in       map[*slot][]*double
	begun    []*double
	selected map[*graph.Value][]*double    // ambiguous member selections only
	supplied map[*graph.Value]*graph.Value // substituted value to answering double, if known
	cleared  map[*graph.Value]boundary

	expected []*expectation
	promises map[*graph.Value]verdict // whether each call of a double gives a promise
	loose    map[*graph.Value]bool    // the doubles of which some member may be something else
}

// stage puts doubles in their places and takes them away.
type stage struct{ *state }

// doubles does what the rows of doubles say.
type doubles struct{ *reading }

// ofDouble says that a step is about a double, not a check or an ordinary call.
func ofDouble(s checks.Step) bool {
	return s.Row.Effect == "double" || s.Row.Sets != "" || slices.Contains(s.Unknown, "sets") || s.Row.Effect == "scoped_state" && started(s.Gives)
}

func leftOpen(s checks.Step, keys ...string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return slices.Contains(s.Unknown, k) })
}

func (r doubles) step(s checks.Step, operands []*graph.Value) *graph.Value {
	on := r.receiver(s.At)
	known := r.about[on]
	switch {
	case leftOpen(s, "replaces", "during", "ends"):
		return r.opened(s, on, operands)
	case s.Row.Clears && s.Row.Sets != "":
		if s.Row.Ends == "this" && known.double != nil && !s.Row.HasResult() {
			// A saved handle survives restoration, but neither its default
			// answer nor its queued answers do.
			r.set(r.memberSlot(on, givesMember), nil)
			r.set(r.memberSlot(on, nextMember), nil)
			return r.ends(s, on, operands)
		}
		s.Unknown = append(slices.Clone(s.Unknown), "clears") // what else it takes away depends on how the double was made
		return r.opened(s, on, operands)
	case s.Row.Ends != "":
		return r.ends(s, on, operands)
	case s.Row.Clears:
		r.effect(s, nil, operands)
		return on
	case s.Row.Replaces != nil:
		return r.replaces(s, on, operands)
	case s.Row.Effect == "scoped_state":
		return r.holder(s, operands)
	case s.Row.During == "open" && known.double != nil && known.double.at != nil:
		stage{&r.state}.begin(known.double)
		r.effect(s, nil, operands)
		return known.double.value
	case (s.Row.Sets != "" || s.Row.Original != "") && on != nil && s.Row.Yields == "" && known.runs == nil:
		var first *graph.Value
		if known.double != nil {
			first = known.double.first
		}
		r.configure(on, s, first)
		return on
	case s.Row.Effect == "double" && s.Row.During == "":
		v := r.effect(s, nil, operands)
		v.Origin.Total = true
		r.about[v] = about{answers: true}
		r.automatic(v, s)
		if s.Row.Settles != "" {
			r.standing.promises[v] = yes
		}
		r.configure(v, s, nil)
		r.fill(v, s)
		return v
	}
	if s.Row.During != "" {
		s.Unknown = append(slices.Clone(s.Unknown), "replaces") // it stands in for something, and does not say what
	}
	return r.opened(s, on, operands)
}

// fill puts what the maker of a double was given into its members. One that takes
// its members from a type fails for a name that the type does not have.
func (r doubles) fill(v *graph.Value, s checks.Step) {
	for _, o := range s.Operands {
		if o.Role != frameworks.AsMember {
			continue
		}
		r.set(r.memberSlot(v, o.Label), r.valueOf(o.Node))
		if r.standing.loose[v] {
			v.Origin.Total = false
			r.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, s.At, nil)
		}
	}
}

// receiver is the value that a link was reached through.
func (r *reading) receiver(at syntax.Node) *graph.Value {
	if at.Kind() == syntax.Call {
		at = at.One(syntax.PartCallee)
	}
	if !at.Valid() || at.Kind() != syntax.Member {
		return nil
	}
	return r.valueOf(at.One(syntax.PartObject))
}

// holder makes something through which a test makes doubles that end with it.
func (r doubles) holder(s checks.Step, operands []*graph.Value) *graph.Value {
	v := r.effect(s, nil, operands)
	v.Origin.Total = true
	d := &double{made: v.Origin, value: r.made(s.At, "id"), during: s.Row.During, scope: true}
	r.about[d.value] = about{chain: s.Gives, double: d}
	r.about[v] = about{double: d}
	return v
}

// replaces makes a double for a binding. It stands there at once, unless a
// block or a later call begins it.
func (r doubles) replaces(s checks.Step, by *graph.Value, operands []*graph.Value) *graph.Value {
	at, original, id := r.place(s.Replaces)
	if at == nil {
		s.Unknown = append(slices.Clone(s.Unknown), "replaces")
		return r.opened(s, by, operands)
	}
	v := r.effect(s, nil, operands)
	v.Origin.Total, v.Origin.Replacement = true, &graph.Replacement{}
	d := &double{made: v.Origin, at: at, value: v, first: original, by: by, during: s.Row.During}
	d.owner = r.valueOf(s.Replaces.Object)
	if id.Outcome == resolve.External {
		d.away = id.FullName()
		d.module = d.owner != nil && len(id.Members) == 1 && d.owner.MayBeOfProduction
	}
	r.about[v] = about{double: d}
	switch {
	case s.Row.Sets == "binding":
		if d.value = r.givenBy(s); d.value == nil || vague(s) {
			d.value = stage{&r.state}.uncertain(s.At)
		} else if prior := r.about[original]; prior.runs != nil || prior.class().Valid() {
			// A saved selection keeps its own authority beyond restoration.
			d.value = selectedValue(&r.state, s.At, d.owner, d.value)
		}
	case started(s.Gives):
		d.value = r.made(s.At, "id")
		r.about[d.value] = about{answers: true, chain: s.Gives}
		r.automatic(d.value, s)
		r.configure(d.value, s, original)
	default:
		r.about[v] = about{answers: true, double: d}
		r.automatic(v, s)
		r.configure(v, s, original)
	}
	if s.Row.Original == "not_called" && s.Row.Sets != "binding" && !r.settlesAtOnce(original) {
		r.standing.promises[d.value] = perhaps // a double of an async function can be async too
	}
	within := r.about[by].double
	if within != nil && within.scope {
		within.within = append(within.within, d)
	}
	if d.during != "block" || within != nil && within.scope {
		// A spy can reuse an existing double instead of wrapping it.
		// Restoring it need not expose the previous configured answer.
		if s.Row.Original == "called" && r.about[original].double != nil {
			spread{&r.state}.lose(at, v)
		}
		stage{&r.state}.begin(d)
	}
	if s.Row.Returns == "given" {
		return d.value
	}
	return v
}

func (w stage) uncertain(at syntax.Node) *graph.Value {
	v := w.made(at, "id")
	v.Unknown = true
	return v
}

// place finds the binding that a path or an object and a member name, what
// stands there, and what it is. The binding is nil if that is not known.
func (r doubles) place(at checks.Replaced) (*slot, *graph.Value, resolve.Identity) {
	if at.Path.Valid() {
		name := r.text(at.Path)
		id := r.Path(at.Path, name)
		if name == "" || id.Outcome == resolve.Unknown || id.Binding == (resolve.Binding{}) {
			return nil, nil, id
		}
		s := r.slotOf(id.Binding)
		return s, r.stands(s, at.Path, id), id
	}
	if !at.Object.Valid() || r.text(at.Member) == "" {
		return nil, nil, resolve.Identity{}
	}
	object := r.valueOf(at.Object)
	if object == nil {
		return nil, nil, resolve.Identity{}
	}
	object = r.represented(object)
	s, id := stage{&r.state}.placeOf(object, r.text(at.Member))
	return s, r.stands(s, at.Object, id), id
}

// text is what a constant text says, or empty.
func (r doubles) text(n syntax.Node) string {
	if !n.Valid() {
		return ""
	}
	if c, ok := r.Constant(n); ok && c.Literal.Complete && c.Literal.Form == "text" {
		return c.Literal.Value
	}
	return ""
}

// stands is what a place holds now, or its declaration if nothing wrote it.
func (r doubles) stands(s *slot, at syntax.Node, id resolve.Identity) *graph.Value {
	if v := r.now.env.get(s); v != nil {
		return v
	}
	v := r.made(at, "id")
	if name := id.FullName(); name != "" {
		v.Raw = name // the call that makes the double may name it in a text
	}
	r.declared(v, id, nil)
	r.discover(s, v)
	return v
}

// placeOf is where a member is kept. That of a module or a class is kept by its
// binding, since many names can lead to it.
func (w stage) placeOf(held *graph.Value, name string) (*slot, resolve.Identity) {
	// A replacement changes the value without changing the written name.
	if owner := w.about[held].namespace(); owner != nil {
		if id := w.Named(*owner, name); id.Binding != (resolve.Binding{}) {
			return w.slotOf(id.Binding), id
		}
	}
	return w.memberSlot(held, name), resolve.Identity{}
}

func (w stage) begin(d *double) {
	if d.scope {
		return
	}
	if d.before == nil {
		d.before = &slot{at: w.nextSlot()}
	}
	w.invalidatePeers(d)
	w.set(d.before, w.now.env.get(d.at))
	if !slices.Contains(w.standing.in[d.at], d) {
		w.stands(d)
		d.start = boundary{w.test, len(w.test.Operations)}
		w.standing.begun = append(w.standing.begun, d)
	}
	w.set(d.at, d.value)
}

// Installing or restoring through another name can change an existing spy.
func (w stage) invalidatePeers(d *double) {
	for _, other := range w.overlap(d.at) {
		spread{w.state}.lose(other.at, d.value)
	}
}

// stands notes that a double can be in a place from here on.
func (w stage) stands(d *double) {
	w.standing.in[d.at] = append(w.standing.in[d.at], d)
	if d.at.stood == 0 {
		d.at.stood = w.tick()
	}
}

// An undo consumes the saved binding. Repeating it must leave later
// assignments and replacements from another owner alone.
func (w stage) end(d *double) {
	for _, x := range slices.Backward(d.within) {
		w.end(x)
	}
	if d.before == nil {
		return
	}
	if v := w.now.env.get(d.before); v != nil {
		w.invalidatePeers(d)
		w.set(d.at, w.restored(v, d.at))
		w.set(d.before, nil)
	}
}

// A saved value can itself be a join. Only an absent entry on a path
// means that path keeps the current binding instead.
func (w stage) restored(saved *graph.Value, at *slot) *graph.Value {
	if saved.Kind != graph.JoinKind {
		return saved
	}
	values := make([]*graph.Value, len(w.now.paths))
	missing := false
	for i, p := range w.now.paths {
		v := p.on(saved)
		if v.Kind == graph.JoinKind {
			if p.choiceOf(v) == nil {
				return w.joined([]*graph.Value{saved, w.now.env.get(at)})
			}
			missing = true
			v = p.on(w.now.env.get(at))
		}
		values[i] = v
	}
	if !missing {
		return saved
	}
	if slices.ContainsFunc(values, func(v *graph.Value) bool { return v != values[0] }) {
		return w.joined(values)
	}
	return values[0]
}

func (d *double) ended(e *env) bool { return d.before != nil && e.get(d.before) == nil }

// ends does what a call that ends one double or all of them says.
func (r doubles) ends(s checks.Step, on *graph.Value, operands []*graph.Value) *graph.Value {
	d := r.about[on].double
	switch {
	case s.Row.Ends == "all":
		for _, x := range slices.Backward(r.standing.begun) {
			switch w := (stage{&r.state}); {
			case x.by == on || !w.own(on) && !w.own(x.by),
				w.about[on].supplier.Name != "" && w.about[on].supplier == w.about[x.by].supplier:
				w.end(x)
			case !w.own(on):
				w.doubted(x, x.value) // it may be among those that the framework itself began
			}
		}
	case d == nil:
		return r.opened(s, on, operands)
	default:
		stage{&r.state}.end(d)
	}
	v := r.effect(s, nil, operands)
	v.Origin.Total = true
	return v
}

// own says that an object keeps the doubles made through it apart from others.
func (w stage) own(v *graph.Value) bool {
	return w.about[v].instance != nil || started(w.about[v].chain)
}

// around keeps doubles in place while code runs, whatever way it is left.
func (w *walker) around(n syntax.Node, made []*double, run func()) {
	base := w.fork()
	out := w.watch(n, func() {
		for _, d := range made {
			stage{&w.state}.begin(d)
		}
		run()
	})
	w.cleanup(base, out, func() {
		for _, d := range slices.Backward(made) {
			stage{&w.state}.end(d)
		}
	})
}

// Resource acquisition only begins doubles represented by actual values.
func (w stage) among(v *graph.Value, seen map[*graph.Value]bool) []*double {
	found, _ := w.candidates(v, seen, nil)
	return found
}

// affected gives the possible targets of a change to a double, and
// whether the read itself is only a temporary stand-in for those targets.
func (w stage) affected(on *graph.Value) ([]*double, bool) {
	if from := w.someOf[on]; on.IndexAccess && from != nil && from.Kind == graph.JoinKind {
		found, _ := w.candidates(from, map[*graph.Value]bool{}, w.standing.selected)
		return found, false
	}
	ds := w.possible(on)
	return ds, len(ds) > 0
}

// possible returns all the candidates of a value containing an ambiguous
// member read. A join may also include a directly held double.
func (w stage) possible(v *graph.Value) []*double {
	if v == nil || v.Kind != graph.JoinKind || len(w.standing.selected) == 0 {
		ds := w.standing.selected[v]
		w.cost.Work += len(ds)
		return ds
	}
	found, ambiguous := w.candidates(v, map[*graph.Value]bool{}, w.standing.selected)
	if !ambiguous {
		return nil
	}
	return found
}

func (w stage) candidates(v *graph.Value, seen map[*graph.Value]bool, selected map[*graph.Value][]*double) ([]*double, bool) {
	var out []*double
	added := map[*double]bool{}
	ambiguous := false
	pending := []*graph.Value{v}
	for len(pending) != 0 {
		i := len(pending) - 1
		x := pending[i]
		pending = pending[:i]
		if x == nil || seen[x] {
			continue
		}
		seen[x] = true
		ds := selected[x]
		if d := w.about[x].double; d != nil {
			ds = []*double{d}
		} else if len(ds) > 0 {
			ambiguous = true
			w.cost.Work += len(ds)
		} else if x.Kind == graph.JoinKind {
			w.cost.Work += len(x.Deps)
			for _, child := range slices.Backward(x.Deps) {
				pending = append(pending, child)
			}
		}
		for _, d := range ds {
			if !added[d] {
				added[d] = true
				out = append(out, d)
			}
		}
	}
	return out, ambiguous
}

// doubted says that other code may have begun or ended a double.
func (w stage) doubted(d *double, by *graph.Value) {
	if d.at == nil {
		for _, x := range d.within {
			w.doubted(x, by)
		}
		return
	}
	if !slices.Contains(w.standing.in[d.at], d) {
		w.stands(d)
	}
	spread{w.state}.lose(d.at, by)
}
