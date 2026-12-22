package graph

import (
	"maps"
	"slices"
	"sort"
	"strings"
)

// UnmodeledUse is a use in a declaration, or in a helper it runs, that no
// check carries: syntax that lowering dropped, a branch condition, or storage
// that a helper reads. Values lists what the name may hold there. Unbounded
// marks a name whose sources could not be resolved, so it may hold anything.
type UnmodeledUse struct {
	Site      Span
	Name      string
	Reason    string
	Values    []*Value
	Unbounded bool
}

const (
	useDropped = "syntax that is not modeled"
	useBranch  = "a branch condition"
	useShared  = "code outside this subtest"
	useStored  = "a helper that reads shared storage"
)

// maxHolderSteps bounds the alias walk of one declaration.
const maxHolderSteps = 4096

// heldUse is a use before it is joined to the values of one lowered test.
type heldUse struct {
	at      Span
	name    string
	reason  string
	holders holders
}

// holders locates everything a binding may hold: the initializers that reach
// it and the parameters of the declaration it is read in.
type holders struct {
	sources   []Span
	params    []string
	unbounded bool
}

// carriedUses indexes the reads that lowering kept. Control holds the ones
// that decide a branch. Quiet spans run only on a failing path, only produce
// output, or never run.
type carriedUses struct {
	terms, control map[[2]int]bool
	// checked holds the reads that a check evaluates. A failing guard keeps
	// its branch beside the check made from its condition.
	checked   map[[2]int]bool
	wide      map[string][]Span
	receivers map[int]string
	quiet     []Span
	checks    map[[2]int]string
	setup     []Span
	// binds holds names that a framework binds without an assignment.
	binds map[string][]Span
}

func newCarriedUses(events []event) *carriedUses {
	c := &carriedUses{terms: map[[2]int]bool{}, control: map[[2]int]bool{}, checked: map[[2]int]bool{}, wide: map[string][]Span{}, receivers: map[int]string{}, checks: map[[2]int]string{}, binds: map[string][]Span{}}
	c.events(events)
	return c
}

func (c *carriedUses) term(t term, into map[[2]int]bool) {
	key := [2]int{t.at.Start, t.at.End}
	if t.kind != "" {
		c.terms[key] = true
		if into != nil {
			into[key] = true
		}
		if t.kind == "id" && t.at.End-t.at.Start != len(t.raw) {
			c.wide[t.raw] = append(c.wide[t.raw], t.at)
		}
		if t.receiver != "" {
			c.receivers[t.at.Start] = t.receiver
		}
	}
	for _, a := range t.args {
		c.term(a, into)
	}
}

func (c *carriedUses) events(events []event) {
	for _, e := range events {
		var into map[[2]int]bool
		switch {
		case e.op == "if" || e.op == "loop" && e.expr != "items" && e.expr != "foreach":
			into = c.control
		case e.op == "check":
			into = c.checked
		}
		for _, t := range e.args {
			c.term(t, into)
		}
		if e.hasMsg {
			c.term(e.msg, nil)
		}
		switch e.op {
		case "bind":
			for _, name := range e.names {
				name = name[strings.LastIndexAny(name, ".>")+1:]
				for _, t := range e.args {
					c.binds[name] = append(c.binds[name], t.at)
				}
			}
		case "fail", "nonfatal", "throw", "skip", "output":
			c.quiet = append(c.quiet, e.at)
		case "region":
			if e.expr == "uninvoked" {
				c.quiet = append(c.quiet, e.at)
			}
		case "check":
			c.checks[[2]int{e.at.Start, e.at.End}] = e.name
		case "setup", "defer":
			c.setup = append(c.setup, e.at)
		}
		c.events(e.body)
		c.events(e.other)
		c.events(e.cleanup)
	}
}

func (c *carriedUses) carries(r nameRead) bool {
	if c.terms[[2]int{r.at.Start, r.at.End}] || c.receivers[r.at.Start] == r.name {
		return true
	}
	return slices.ContainsFunc(c.wide[r.name], func(s Span) bool { return s.Start <= r.at.Start && r.at.End <= s.End })
}

// covering merges spans so one binary search decides containment.
type covering []Span

func cover(spans []Span) covering {
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var out covering
	for _, s := range spans {
		if n := len(out); n > 0 && s.Start <= out[n-1].End {
			out[n-1].End = max(out[n-1].End, s.End)
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c covering) contains(at Span) bool {
	i := sort.Search(len(c), func(i int) bool { return c[i].End >= at.End })
	return i < len(c) && c[i].Start <= at.Start
}

func within(at, outer Span) bool { return outer.Start <= at.Start && at.End <= outer.End }

// recordUses finds what each test and helper reads outside its lowered facts.
// It runs before the events are packed and the tree is released.
func (s source) recordUses(root *node, defs []unit) {
	if !TestFile(s.path) {
		return
	}
	scan := &useScan{source: s}
	scan.walk(nil, root, -1)
	scan.resolveAll()
	order := make([]*unit, 0, len(defs))
	for i := range defs {
		// A conditional transfer models its whole body already.
		if u := &defs[i]; (u.test || u.testOnly) && !u.unknown && u.loss == nil && u.transfer == nil {
			order = append(order, u)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].Start != order[j].Start {
			return order[i].Start < order[j].Start
		}
		return order[i].End > order[j].End
	})
	parents, nested := map[*unit]*unit{}, map[*unit][]Span{}
	var open []*unit
	for _, u := range order {
		for len(open) > 0 && open[len(open)-1].End < u.End {
			open = open[:len(open)-1]
		}
		if n := len(open); n > 0 && u.test && open[n-1].test {
			parents[u] = open[n-1]
			nested[open[n-1]] = append(nested[open[n-1]], u.Span)
		}
		open = append(open, u)
	}
	shared := map[binding]*sharedReads{}
	captured := map[*unit][]binding{}
	for _, u := range order {
		captured[u] = scan.recordUnit(u, parents[u] != nil, cover(nested[u]), shared)
	}
	for _, u := range order {
		for _, b := range captured[u] {
			if r, ok := shared[b].outside(scan, u, captured[u]); ok {
				u.uses = append(u.uses, heldUse{r.at, r.name, useShared, scan.holders(u, b, nil)})
			}
		}
	}
}

// sharedReads summarizes who reads a parent local across the parent test and
// the tests nested in it. Two distinct owners are enough for any query.
type sharedReads struct {
	owners []*unit
	reads  []nameRead
	// inits are reads that only supply another local.
	inits     []nameRead
	truncated bool
}

const maxSharedInits = 64

func (s *sharedReads) add(owner *unit, r nameRead) {
	if r.init >= 0 {
		if len(s.inits) < maxSharedInits {
			s.inits = append(s.inits, r)
		} else {
			s.truncated = true
		}
		return
	}
	if len(s.owners) < 2 && !slices.Contains(s.owners, owner) {
		s.owners, s.reads = append(s.owners, owner), append(s.reads, r)
	}
}

// outside finds a read that another owner makes. An initializer that runs
// before u is part of its setup when u also reads what it initializes.
func (s *sharedReads) outside(scan *useScan, u *unit, captured []binding) (nameRead, bool) {
	if s == nil {
		return nameRead{}, false
	}
	for i, owner := range s.owners {
		if owner != u {
			return s.reads[i], true
		}
	}
	for _, r := range s.inits {
		if within(r.at, u.Span) {
			continue
		}
		if s.truncated || r.at.Start > u.Start || !slices.Contains(captured, scan.stores[r.init].resolvedTo) {
			return r, true
		}
	}
	return nameRead{}, false
}

func (u *useScan) unitReads(at Span) []nameRead {
	lo := sort.Search(len(u.reads), func(i int) bool { return u.reads[i].at.Start >= at.Start })
	hi := lo
	for hi < len(u.reads) && u.reads[hi].at.Start < at.End {
		hi++
	}
	return u.reads[lo:hi]
}

// recordUnit records the uses in d that no check carries. It returns the
// locals of an enclosing test that d captures.
func (u *useScan) recordUnit(d *unit, inner bool, nested covering, shared map[binding]*sharedReads) []binding {
	carried := newCarriedUses(d.events)
	for _, g := range u.guardsIn(d.Span) {
		// Lowering turned this statement into a check, so its body only runs
		// once that check has failed. A type guard also consumes its binding.
		switch carried.checks[[2]int{g.statement.Start, g.statement.End}] {
		case "":
		case "type":
			carried.quiet = append(carried.quiet, g.statement)
		default:
			carried.quiet = append(carried.quiet, g.body)
		}
	}
	quiet := cover(carried.quiet)
	reads := slices.Clone(u.unitReads(d.Span))
	for _, at := range carried.setup {
		if !within(at, d.Span) {
			reads = append(reads, u.unitReads(at)...)
		}
	}
	seen, outer := map[binding]bool{}, map[binding]bool{}
	var captured []binding
	for _, r := range reads {
		if quiet.contains(r.at) {
			continue
		}
		b := u.bindingOf(r)
		own := b.scope >= 0 && u.scopes[b.scope].start >= d.Start && u.scopes[b.scope].end <= d.End
		if b.scope < 0 && !d.test {
			if d.free == nil {
				d.free = map[string]bool{}
			}
			d.free[r.name] = true
		}
		if inner && !own && b.scope >= 0 && !outer[b] {
			outer[b] = true
			captured = append(captured, b)
		}
		if b.scope >= 0 && (inner && !own || own && len(nested) > 0) && !nested.contains(r.at) {
			if shared[b] == nil {
				shared[b] = &sharedReads{}
			}
			shared[b].add(d, r)
		}
		reason := useDropped
		if at := [2]int{r.at.Start, r.at.End}; carried.control[at] && !carried.checked[at] {
			reason = useBranch
		} else if carried.carries(r) {
			continue
		}
		binds := carried.binds[r.name]
		if b.scope >= 0 {
			binds = nil
		}
		if seen[b] || len(u.byName[b]) == 0 && len(binds) == 0 && !u.isParam(d, b) {
			// Functions, types and imports never hold a result.
			continue
		}
		seen[b] = true
		d.uses = append(d.uses, heldUse{r.at, r.name, reason, u.holders(d, b, binds)})
	}
	if !d.test {
		return nil
	}
	spans := cover(append(slices.Clone(carried.setup), d.Span))
	for i := range u.stores {
		s := &u.stores[i]
		if _, known := d.stored[s.name]; known || s.resolvedTo.scope >= 0 || s.source.Path == "" || !spans.contains(s.source) {
			continue
		}
		if d.stored == nil {
			d.stored = map[string]holders{}
		}
		d.stored[s.name] = u.holders(d, s.resolvedTo, nil)
	}
	return captured
}

func (u *useScan) guardsIn(at Span) []guardedBody {
	lo := sort.Search(len(u.guards), func(i int) bool { return u.guards[i].statement.Start >= at.Start })
	hi := lo
	for hi < len(u.guards) && u.guards[hi].statement.Start < at.End {
		hi++
	}
	return u.guards[lo:hi]
}

// isParam reports whether b is a parameter of d itself. A parameter of a
// nested closure is a different binding, whatever its spelling.
func (u *useScan) isParam(d *unit, b binding) bool {
	if b.scope < 0 || !slices.Contains(d.params, b.name) {
		return false
	}
	s := u.scopes[b.scope]
	if !s.closure || s.start < d.Start || s.end > d.End {
		return false
	}
	p := u.enclosingClosure(s.parent)
	return p < 0 || u.scopes[p].start < d.Start || u.scopes[p].end > d.End
}

// holders follows assignments back from b to the expressions that supply it.
func (u *useScan) holders(d *unit, b binding, binds []Span) holders {
	out := holders{sources: slices.Clone(binds)}
	seen := map[binding]bool{b: true}
	todo := []binding{b}
	steps := 0
	for len(todo) > 0 {
		cur := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if u.isParam(d, cur) {
			out.params = append(out.params, cur.name)
		}
		for _, i := range u.byName[cur] {
			s := &u.stores[i]
			if s.source.Path != "" {
				out.sources = append(out.sources, s.source)
			}
			for _, r := range u.unitReads(s.source) {
				if steps++; steps > maxHolderSteps {
					out.unbounded = true
					return out
				}
				if next := u.bindingOf(r); !seen[next] {
					seen[next] = true
					todo = append(todo, next)
				}
			}
		}
	}
	return out
}

// attachUses joins the uses of u, and of every helper t runs, to its values.
func (p *program) attachUses(u *unit, t *Test) {
	var byStart []*Value
	attach := func(site Span, name, reason string, h holders, d *unit, args []*Value) {
		use := UnmodeledUse{Site: site, Name: name, Reason: reason, Unbounded: h.unbounded}
		for i, param := range d.params {
			switch {
			case !slices.Contains(h.params, param):
			case i < len(args):
				use.Values = append(use.Values, args[i])
			case !d.test:
				// A test's own parameter was bound before the operation ran.
				use.Unbounded = true
			}
		}
		if len(h.sources) > 0 && byStart == nil {
			byStart = slices.Clone(t.Values)
			sort.SliceStable(byStart, func(i, j int) bool { return byStart[i].Start < byStart[j].Start })
		}
		known := len(use.Values) > 0 || len(h.sources) == 0 || use.Unbounded
		for _, s := range h.sources {
			for i := sort.Search(len(byStart), func(i int) bool { return byStart[i].Start >= s.Start }); i < len(byStart) && byStart[i].Start < s.End; i++ {
				if v := byStart[i]; v.Path == s.Path && v.End <= s.End {
					known = true
					if !literal(v) {
						use.Values = append(use.Values, v)
					}
				}
			}
		}
		use.Unbounded = use.Unbounded || !known
		t.Unmodeled = append(t.Unmodeled, use)
	}
	for _, use := range u.uses {
		attach(use.at, use.name, use.reason, use.holders, u, t.Parameters)
	}
	names := slices.Sorted(maps.Keys(u.stored))
	for _, op := range t.Operations {
		h := p.helpers[op.Target]
		if h == nil || op.Summary == nil {
			continue
		}
		for _, use := range h.uses {
			attach(use.at, use.name, use.reason, use.holders, h, op.Arguments)
		}
		for _, name := range names {
			if h.free[name] {
				attach(op.Span, name, useStored, u.stored[name], u, t.Parameters)
			}
		}
	}
}
