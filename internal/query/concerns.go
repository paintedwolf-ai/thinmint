package query

import "slices"

// place is what a reference names: a variable by its number, or a root of the
// scope, and the fields below it. Parameters of a predicate have negative numbers.
type place struct {
	root     string
	variable int
	fields   []string
}

func (p place) below(fields []string) place {
	p.fields = slices.Concat(p.fields, fields)
	return p
}

func (f *ownerFrame) place(ref *expression) place {
	if ref.op != "ref" {
		return place{}
	}
	if ref.slot >= 0 {
		return f.places[ref.slot].below(ref.fields)
	}
	return place{root: ref.name}.below(ref.fields)
}

// way is one way for a condition to hold: the facts that must be true of
// several places at once, and the variables that must exist.
type way struct {
	facts [][]place
	bound []boundPlace
}

type boundPlace struct {
	variable int
	from     place
}

const maxWays, maxCallDepth = 64, 12

// ways lists how e can hold, or how it can fail to. It gives none where it cannot
// list them all. calls are the predicates it is inside of.
func (c *compiler) ways(f *ownerFrame, e *expression, negated bool, calls ...string) []way {
	nothing := []way{{}} // e says nothing that ties two places together
	switch e.op {
	case "all", "any":
		if (e.op == "any") != negated {
			var out []way
			for _, a := range e.args {
				some := c.ways(f, a, negated, calls...)
				if out = append(out, some...); some == nil || len(out) > maxWays {
					return nil
				}
			}
			return out
		}
		out := nothing
		for _, a := range e.args {
			some := c.ways(f, a, negated, calls...)
			if len(out)*len(some) > maxWays {
				return nil
			}
			var both []way
			for _, x := range out {
				for _, y := range some {
					both = append(both, way{slices.Concat(x.facts, y.facts), slices.Concat(x.bound, y.bound)})
				}
			}
			out = both
		}
		return out
	case "not":
		return c.ways(f, e.args[0], !negated, calls...)
	case "fact":
		if negated {
			return nothing
		}
		var about []place
		for _, a := range e.args {
			if a.op == "ref" {
				about = append(about, f.place(a))
			}
		}
		return []way{{facts: [][]place{about}}}
	case "exists", "none", "every":
		if (e.op == "exists") == negated {
			return nothing
		}
		inner := f.bind(e)
		out := c.ways(&inner, e.args[1], e.op == "every", calls...)
		for i := range out {
			out[i].bound = append(slices.Clone(out[i].bound), boundPlace{inner.places[e.slot].variable, f.place(e.args[0])})
		}
		return out
	case "call":
		body := c.plan.predicates[e.name]
		if body == nil || len(calls) == maxCallDepth || slices.Contains(calls, e.name) {
			return nil
		}
		inner := ownerFrame{reg: c.reg, made: &c.variables}
		for i, typ := range c.signatures[e.name] {
			inner.types[i], inner.places[i] = typ, f.place(e.args[i])
		}
		return c.ways(&inner, body, negated, append(slices.Clone(calls), e.name)...)
	}
	return nothing
}

// asksAbout says that u is a conclusion about v only: each way for a hidden check
// to refute it ties the check to v by facts, directly or through variables that
// facts tie to v or that are bound from it. A collection that two values are in
// ties neither to the other.
func (u universal) asksAbout(v place) bool {
	return len(u.ways) > 0 && !slices.ContainsFunc(u.ways, func(w way) bool { return !w.ties(u.element, v) })
}

func (w way) ties(element int, v place) bool {
	from := map[int]place{element: {}}
	for _, b := range w.bound {
		from[b.variable] = b.from
	}
	tied := map[int]bool{}
	is := func(p place) bool {
		return tied[p.variable] || p.root == v.root && p.variable == v.variable &&
			len(p.fields) >= len(v.fields) && slices.Equal(p.fields[:len(v.fields)], v.fields)
	}
	for again := true; again; {
		again = false
		tie := func(variable int) {
			if _, own := from[variable]; own && !tied[variable] {
				tied[variable], again = true, true
			}
		}
		for _, about := range w.facts {
			if slices.ContainsFunc(about, is) {
				for _, p := range about {
					tie(p.variable)
				}
			}
		}
		for _, b := range w.bound {
			if is(b.from) {
				tie(b.variable)
			}
		}
	}
	for variable := range tied { // a part of the check stands for it
		for p, ok := from[variable]; ok; p, ok = from[variable] {
			if variable == element {
				return true
			}
			variable = p.variable
		}
	}
	return false
}

// given restates the ways of a predicate in terms of the caller's arguments.
func given(ways []way, arguments []place) []way {
	restate := func(p place) place {
		if p.variable < 0 {
			return arguments[-p.variable-1].below(p.fields)
		}
		return p
	}
	out := make([]way, len(ways))
	for i, w := range ways {
		for _, about := range w.facts {
			var next []place
			for _, p := range about {
				next = append(next, restate(p))
			}
			out[i].facts = append(out[i].facts, next)
		}
		for _, b := range w.bound {
			out[i].bound = append(out[i].bound, boundPlace{b.variable, restate(b.from)})
		}
	}
	return out
}
