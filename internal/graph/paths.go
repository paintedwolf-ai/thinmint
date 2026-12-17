package graph

import (
	"maps"
	"slices"
	"strings"
)

// The lowered control tree bounds the set of successor blocks. Route
// enumeration records a concrete path for each modeled transfer. A symbolic
// iteration represents the first iteration only.
type instruction struct {
	at                   Span
	op                   string
	guard                *Value
	check                *Check
	operation            *Operation
	loop                 *Loop
	body, other, cleanup []instruction
	catches, unknown     bool
}
type route struct {
	failed bool
	Path
	exit   string
	guards map[*Value]bool
	defers [][]instruction
}

func (r route) fork() route {
	r.Steps = slices.Clone(r.Steps)
	r.Assumptions = slices.Clone(r.Assumptions)
	r.Checks = slices.Clone(r.Checks)
	r.Operations = slices.Clone(r.Operations)
	r.Visits = slices.Clone(r.Visits)
	r.guards = maps.Clone(r.guards)
	r.defers = slices.Clone(r.defers)
	return r
}

type walker struct {
	work    int
	slots   int
	limited bool
	// assumed holds the calls that carry a call unknown.
	assumed map[*Operation]bool
}

func (w *walker) fork(r route) (route, bool) {
	if w.slots == 0 {
		w.limited = true
		return route{}, false
	}
	w.slots--
	return r.fork(), true
}
func guardValue(v *Value) (bool, bool) {
	if v == nil || v.Unknown {
		return false, false
	}
	if v.Kind == "bool" {
		return strings.EqualFold(v.Raw, "true"), true
	}
	if v.Kind == "number" {
		return v.Raw != "0", true
	}
	if v.Kind == "text" {
		s, ok := v.StringValue()
		return s != "", ok
	}
	return false, false
}
func (w *walker) execute(block []instruction, states []route, catch bool) []route {
	for _, i := range block {
		w.work += len(states)
		if w.work > 20000 {
			w.limited = true
			return nil
		}
		var next []route
		for _, r := range states {
			if r.exit != "" {
				next = append(next, r)
				continue
			}
			r.Unknown = r.Unknown || i.unknown
			r.Construct = r.Construct || i.unknown
			if i.operation != nil {
				r.Operations = append(r.Operations, i.operation)
				if w.assumed[i.operation] {
					r.Assumptions = append(r.Assumptions, i.operation)
				}
				next = append(next, r)
				continue
			}
			r.Steps = append(r.Steps, i.at)
			switch i.op {
			case "nonfatal":
				r.failed = true
			case "check":
				r.Checks = append(r.Checks, i.check)
				if i.check.Kind == "constant" && len(i.check.Operands) > 0 {
					if v, ok := guardValue(i.check.Operands[0]); ok && v == (i.check.Variant == "negated") {
						r.exit = "throw"
					}
				} else if catch {
					if failed, ok := w.fork(r); ok {
						failed.exit = "throw"
						next = append(next, failed)
					}
				}
			case "return", "fail", "skip", "throw", "break", "continue":
				r.exit = i.op
				if i.op == "return" {
					r.EarlyReturn = true
				}
			case "defer":
				r.defers = append(r.defers, i.body)
			case "helper":
				for _, branch := range w.execute(i.body, []route{r}, catch) {
					if branch.exit == "return" {
						branch.exit = ""
						branch.EarlyReturn = false
					}
					next = append(next, branch)
				}
				continue
			case "if":
				actual, known := guardValue(i.guard)
				if !known {
					actual, known = r.guards[i.guard]
				}
				r.Conditional = true
				if !known {
					if alt, ok := w.fork(r); ok {
						alt.guards[i.guard] = false
						next = append(next, w.execute(i.other, []route{alt}, catch)...)
					}
					r.guards[i.guard] = true
				}
				sub := i.body
				if known && !actual {
					sub = i.other
				}
				next = append(next, w.execute(sub, []route{r}, catch)...)
				continue
			case "loop":
				bound := iterations(i.guard)
				r.Unknown = r.Unknown || bound == opaque
				if bound != once && bound != multiple {
					if empty, ok := w.fork(r); ok {
						empty.Visits = append(empty.Visits, &Visit{Loop: i.loop})
						next = append(next, empty)
					}
				}
				if bound != empty {
					r.Visits = append(r.Visits, &Visit{Loop: i.loop, Iterations: 1})
					if bound == multiple {
						r.Unknown = true
					}
					for _, branch := range w.execute(i.body, []route{r}, catch) {
						if branch.exit == "break" || branch.exit == "continue" {
							branch.exit = ""
						}
						next = append(next, branch)
					}
				}
				continue
			case "try":
				for _, branch := range w.execute(i.body, []route{r}, i.catches || catch) {
					branches := []route{branch}
					if i.catches && branch.exit == "throw" {
						branch.CaughtFailure = true
						branch.exit = ""
						branches = w.execute(i.other, []route{branch}, catch)
					}
					for _, b := range branches {
						next = append(next, w.finish(i.cleanup, b, catch)...)
					}
				}
				continue
			}
			next = append(next, r)
		}
		states = next
	}
	return states
}
func (w *walker) finish(cleanup []instruction, r route, catch bool) []route {
	prev := r.exit
	r.exit = ""
	states := w.execute(cleanup, []route{r}, catch)
	for i := range states {
		if states[i].exit == "" || prev == "fail" || prev == "skip" {
			states[i].exit = prev
		}
	}
	return states
}

// routes builds paths for every declaration without a declaration unknown.
func (t *Test) routes(block []instruction) {
	if t.Skipped || t.Widest() == DeclarationExtent {
		return
	}
	w := walker{slots: 255, assumed: map[*Operation]bool{}}
	for _, u := range t.Unknowns {
		if u.Extent == CallExtent && u.Call != nil {
			w.assumed[u.Call] = true
		}
	}
	incomplete := t.Incomplete()
	initial := route{guards: map[*Value]bool{}}
	for _, r := range w.execute(block, []route{initial}, false) {
		paths := []route{r}
		for i := len(r.defers) - 1; i >= 0; i-- {
			var next []route
			for _, p := range paths {
				next = append(next, w.finish(r.defers[i], p, false)...)
			}
			paths = next
		}
		for _, p := range paths {
			if len(p.guards) == 1 && len(p.Visits) == 0 && !p.CaughtFailure {
				for g, taken := range p.guards {
					p.Guard, p.TookThen = g, taken
				}
			}
			p.Unknown = p.Unknown || incomplete
			p.Successful = !p.failed && !t.Skipped && !p.Unknown && (p.exit == "" || p.exit == "return")
			t.Paths = append(t.Paths, &p.Path)
		}
	}
	if w.limited {
		if incomplete {
			// Paths of a declaration with other unknowns support no claim
			// yet, so a budget here costs only those paths.
			t.Paths = nil
			return
		}
		t.declarationUnknown("path budget", t.Span)
	}
}
