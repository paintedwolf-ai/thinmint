package analyze

import (
	"fmt"
	"strings"
)

type Finding struct {
	Title      string  `json:"-"`
	Witness    *string `json:"witness,omitempty"`
	Severity   string  `json:"severity"`
	Slice      Slice   `json:"slice"`
	TestLine   int     `json:"test_line"`
	Incomplete bool    `json:"unresolved_calls,omitempty"`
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
	subject                string
	gated                  bool
	e                      event
	id, detail, key, shape string
	thin                   bool
}
type candidate struct {
	catalog      *Catalog
	u            *unit
	checks       int
	observations []observation
	unknown      bool
}

func where(l location) string { return fmt.Sprintf("%s:%d", l.Path, l.Line) }
func (catalog *Catalog) inspect(original, e event, tracked map[string]bool) observation {
	o := observation{e: e}
	if len(original.args) > 0 {
		a := original.args[0]
		if a.kind == "id" {
			o.subject = a.raw
		} else if a.kind != "call" || len(a.args) == 0 {
			o.subject = a.receiver
		}
	}
	if original.at != e.at {
		o.detail = "Assertion in helper " + where(original.at) + ". "
	}
	if len(e.args) == 2 {
		a, b := e.args[0], e.args[1]
		if a.kind == "call" || b.kind == "call" {
			o.key = e.name + "(" + a.key() + ", " + b.key() + ")"
			o.shape = e.name + "(" + a.shape() + ", " + b.shape() + ")"
		}
	}
	facts, fields := assertion(original, e, tracked)
	if rule := catalog.selectRule("assertion", facts); rule != nil {
		o.id, o.thin = rule.ID, rule.Thin
		o.gated = rule.Gate != nil && !matches(rule.Gate, facts)
		o.detail += placeholder.ReplaceAllStringFunc(rule.Evidence, func(key string) string { return fields[key[1:len(key)-1]] })
	}
	return o
}
func (c candidate) finding(o observation, verdict string) Finding {
	r := c.catalog.Rules[o.id]
	trace := c.slice()
	var terms []string
	for _, a := range o.e.args {
		trace.trace(a, 0)
		terms = append(terms, a.key())
	}
	return Finding{Title: r.Title, Severity: c.severity(o.id), Slice: trace, location: o.e.at, TestLine: c.u.Line, Incomplete: c.unknown, Rule: o.id, Verdict: verdict, Language: c.u.lang, Checks: c.checks, Test: c.u.name, Expression: o.e.expr, Observed: strings.Join(terms, ", "), Evidence: o.detail, Counterexample: r.Risk, Recommendation: r.Advice}
}
