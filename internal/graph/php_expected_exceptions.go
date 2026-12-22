package graph

import "slices"

// phpPostLowerTest turns the expected failures that a framework evaluates
// around the test into checks. Pest's throws modifier covers the whole test,
// so an early return in the body cannot bypass it.
func (pl phpAssertionLowerer) phpPostLowerTest(_ *unit, n *node, _ *[]event, bodyEvents []event) []event {
	b := pl.b
	if _, _, chain, ok := b.phpPestTestChain(n); ok {
		var contract []event
		for _, step := range chain {
			if b.text(field(step, "name")) == "throws" {
				contract = append(contract, event{
					op:    "check",
					name:  "throws",
					fatal: true,
					at:    b.span(step),
					expr:  b.text(step),
					args:  b.terms(phpCallArgs(step), 0),
				})
			}
		}
		return append(contract, bodyEvents...)
	}
	out, _ := phpExpectException(bodyEvents, nil)
	return out
}

func phpExpectsException(e event) bool {
	return e.op == "framework" && (e.name == "phpunit.expectException" || e.name == "phpunit.expectExceptionDetail")
}

// phpExpectException replaces PHPUnit's expectException calls with one check.
// The expectation covers everything that runs after it: the rest of its block
// and the events in after. It reports whether events held an expectation.
func phpExpectException(events, after []event) ([]event, bool) {
	for i, e := range events {
		if phpExpectsException(e) {
			rest := slices.DeleteFunc(slices.Clone(events[i+1:]), phpExpectsException)
			check := phpExceptionCheck(e, append(slices.Clone(rest), after...))
			return append(append(slices.Clone(events[:i]), check), rest...), true
		}
		if !phpHoldsExpectation(e) {
			continue
		}
		out := slices.Clone(events)
		if e.op == "try" && e.name == "" && !slices.ContainsFunc(e.cleanup, phpHoldsExpectation) {
			// Without a catch clause the exception still leaves the block.
			following := append(slices.Clone(e.cleanup), events[i+1:]...)
			out[i].body, _ = phpExpectException(e.body, append(following, after...))
			return out, true
		}
		return slices.Insert(out, i, event{op: "unknown", at: e.at, name: "ambiguous expected exception"}), true
	}
	return events, false
}

func phpHoldsExpectation(e event) bool {
	found := false
	eachEvent([]event{e}, func(x event) { found = found || phpExpectsException(x) })
	return found
}

func phpExceptionCheck(expectation event, following []event) event {
	var calls []term
	ambiguous := false
	for _, e := range following {
		switch e.op {
		case "eval", "bind", "write", "return":
			for _, a := range e.args {
				phpCountCallsInTerm(a, &calls)
			}
		case "if", "loop", "try", "check", "fail", "unknown":
			ambiguous = true
		}
	}
	if ambiguous || len(calls) > 1 {
		return event{op: "unknown", at: expectation.at, name: "ambiguous expected exception"}
	}
	return event{
		op:    "check",
		name:  "throws",
		fatal: true,
		at:    expectation.at,
		expr:  expectation.expr,
		args:  append(slices.Clone(expectation.args), calls...),
	}
}
