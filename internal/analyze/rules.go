package analyze

import (
	"fmt"
	"strings"
)

type Finding struct {
	Severity   string `json:"severity"`
	Slice      Slice  `json:"slice"`
	TestLine   int    `json:"test_line"`
	Incomplete bool   `json:"unresolved_calls,omitempty"`
	location
	Rule           string   `json:"rule"`
	Verdict        string   `json:"verdict"`
	Test           string   `json:"test"`
	Language       string   `json:"language"`
	Checks         int      `json:"recognized_checks"`
	Expression     string   `json:"expression"`
	Observed       string   `json:"resolved_operands"`
	Evidence       string   `json:"evidence"`
	Counterexample string   `json:"counterexample"`
	Recommendation string   `json:"recommendation"`
	Related        []string `json:"related,omitempty"`
}
type observation struct {
	e                      event
	id, detail, key, shape string
	thin                   bool
}
type candidate struct {
	u            *unit
	checks       int
	observations []observation
	unknown      bool
}

func where(l location) string { return fmt.Sprintf("%s:%d", l.Path, l.Line) }
func inspect(original, e event, tracked map[string]bool) observation {
	o := observation{e: e}
	if original.at != e.at {
		o.detail = "Assertion in helper " + where(original.at) + ". "
	}
	set := func(id, detail string, thin bool) observation { o.id = id; o.detail += detail; o.thin = thin; return o }
	if e.name == "constant" {
		return set("T405", "The assertion condition is a literal.", true)
	}
	if e.name == "interaction" {
		return set("T304", "The assertion checks an invocation.", false)
	}
	if len(e.args) == 0 {
		return o
	}
	a := e.args[0]
	if e.name == "truthy" || e.name == "present" || e.name == ".is_some" || e.name == ".is_ok" {
		return set("T103", "Predicate: "+e.name, false)
	}
	if len(e.args) != 2 {
		return o
	}
	b := e.args[1]
	if a.kind == "call" || b.kind == "call" {
		o.key = e.name + "(" + a.key() + ", " + b.key() + ")"
		o.shape = e.name + "(" + a.shape() + ", " + b.shape() + ")"
	}
	if e.name == "equal" {
		if original.args[0].kind == "id" && original.args[0].raw == original.args[1].raw {
			return set("T404", "Same identifier on both sides: "+original.args[0].raw, true)
		}
		if a.kind == "call" && a.key() == b.key() {
			return set("T302", "Both operands resolve to "+a.key()+".", false)
		}
	}
	if original.args[0].literal() && original.args[1].literal() {
		return set("T405", "Both operands are literal syntax.", true)
	}
	if e.name != "contains" && e.name != "excludes" {
		return o
	}
	if path, at := trackedRead(a, tracked); path != "" {
		return set("T101", "Membership in text from a read at "+where(at)+" matching tracked path "+path+".", true)
	}
	value, ok := b.stringValue()
	if !ok {
		return o
	}
	if e.name == "contains" && a.kind == "call" {
		for _, arg := range a.args {
			if v, literal := arg.stringValue(); literal && v == value {
				return set("T301", fmt.Sprintf("Argument %s at %s is also the membership operand.", arg.raw, where(arg.at)), true)
			}
		}
	}
	return set("T201", "Searches for literal "+b.raw+".", false)
}
func (c candidate) finding(o observation, verdict string) Finding {
	r := Rules[o.id]
	trace := c.slice()
	var terms []string
	for _, a := range o.e.args {
		trace.trace(a, 0)
		terms = append(terms, a.key())
	}
	return Finding{Severity: c.severity(o.id), Slice: trace, location: o.e.at, TestLine: c.u.Line, Incomplete: c.unknown, Rule: o.id, Verdict: verdict, Language: c.u.lang, Checks: c.checks, Test: c.u.name, Expression: o.e.expr, Observed: strings.Join(terms, ", "), Evidence: o.detail, Counterexample: r.Risk, Recommendation: r.Advice}
}
