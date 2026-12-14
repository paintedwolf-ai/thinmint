package analyze

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// A probe asks which substitute values satisfy the recognized predicates.
// This layer has no grammar, framework or project names.
type constraint struct {
	op       string
	expected string
}

func (p constraint) accepts(text string) bool {
	switch p.op {
	case "equal":
		return text == p.expected
	case "contains":
		return strings.Contains(text, p.expected)
	case "excludes":
		return !strings.Contains(text, p.expected)
	}
	return false
}

type probe struct {
	candidate
	subject term
	checks  []constraint
}

func (p probe) accepts(text string) bool {
	for _, check := range p.checks {
		if !check.accepts(text) {
			return false
		}
	}
	return len(p.checks) > 0
}

// Never drop an inconvenient assertion when constructing a witness. A second
// subject or an unsupported predicate makes this test ineligible.
func makeProbe(c candidate) (probe, bool) {
	p := probe{candidate: c}
	if c.u.skipped || c.checks == 0 || c.checks != len(c.observations) {
		return p, false
	}
	for _, o := range c.observations {
		e := o.e
		if len(e.args) != 2 {
			return p, false
		}
		switch e.name {
		case "equal", "contains", "excludes":
		default:
			return p, false
		}
		a, b := e.args[0], e.args[1]
		if e.name == "equal" && a.literal() {
			a, b = b, a
		}
		want, ok := b.stringValue()
		if !ok || a.literal() || a.raw == "" {
			return p, false
		}
		if len(p.checks) == 0 {
			p.subject = a
		} else if p.subject.key() != a.key() {
			return p, false
		}
		p.checks = append(p.checks, constraint{e.name, want})
	}
	return p, len(p.checks) > 0
}

func (p probe) finding(id, text, why string) Finding {
	o := p.observations[0]
	o.id = id
	o.detail = why
	f := p.candidate.finding(o, "replacement")
	f.Counterexample = fmt.Sprintf("Substitute %s for the observed result. It satisfies each recognized predicate (%d total) under string semantics.", strconv.Quote(text), len(p.checks))
	f.Evidence += " " + f.Counterexample
	f.Witness = &text
	return f
}

type families map[string][]probe

func (groups families) inspect(r *Report, c candidate) {
	p, ok := makeProbe(c)
	if !ok {
		return
	}
	applyPatterns(r, "test", []probe{p})
	if p.subject.kind == "call" {
		key := p.u.Path + "\x00" + p.subject.shape()
		groups[key] = append(groups[key], p)
	}
}

func (groups families) compare(r *Report) {
	var keys []string
	for k, g := range groups {
		if len(g) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		for _, p := range g[1:] {
			if p.subject.key() != g[0].subject.key() {
				applyPatterns(r, "call_variants", g)
				break
			}
		}
	}
}

func applyPatterns(r *Report, scope string, group []probe) {
	for _, rule := range group[0].catalog.scopes[scope] {
		value, why, ok := rule.match(group)
		if !ok {
			continue
		}
		if len(group) > 1 {
			why += fmt.Sprintf(" Shared across %d eligible tests with the same call structure in this file.", len(group))
		}
		for i, p := range group {
			if rule.Unless != "" && p.uniform(rule.Unless, p.catalog.Rules[rule.Unless].Uniform) {
				continue
			}
			f := p.finding(rule.ID, value, why)
			if rule.Observation {
				f.Verdict = "observation"
			}
			if len(group) > 1 {
				other := group[(i+1)%len(group)]
				f.Related = []string{where(other.u.location) + " " + other.u.name}
			}
			r.Findings = append(r.Findings, f)
		}
	}
}

func (rule pattern) match(group []probe) (string, string, bool) {
	seen := map[string]bool{}
	for _, p := range group {
		for _, x := range p.checks {
			if !slices.Contains(rule.All, x.op) {
				return "", "", false
			}
			seen[x.op] = true
		}
	}
	for _, op := range rule.Require {
		if !seen[op] {
			return "", "", false
		}
	}
	switch rule.Substitute {
	case "empty":
		if acceptsAll(group, "") {
			return "", rule.Risk, true
		}
	case "argument":
		first := group[0]
		if first.subject.kind != "call" {
			break
		}
		for i, a := range first.subject.args {
			v, ok := a.stringValue()
			if !ok {
				continue
			}
			shared := true
			for _, p := range group[1:] {
				if len(p.subject.args) <= i {
					shared = false
					break
				}
				arg, literal := p.subject.args[i].stringValue()
				if !literal || arg != v {
					shared = false
					break
				}
			}
			if shared && acceptsAll(group, v) {
				return v, fmt.Sprintf("Returning argument %d unchanged is sufficient.", i+1), true
			}
		}
	case "constant":
		if v, ok := constantResult(group); ok {
			return v, rule.Risk, true
		}
	}
	return "", "", false
}

func acceptsAll(group []probe, v string) bool {
	for _, p := range group {
		if !p.accepts(v) {
			return false
		}
	}
	return len(group) > 0
}

func constantResult(group []probe) (string, bool) {
	seen := map[string]bool{}
	var required []string
	var fixed *string
	size := 0
	for _, p := range group {
		for _, check := range p.checks {
			switch check.op {
			case "equal":
				value := check.expected
				fixed = &value
			case "contains":
				if !seen[check.expected] {
					// Bound the witness copied into each report entry.
					size += len(check.expected) + 1
					if size > 4096 {
						return "", false
					}
					required = append(required, check.expected)
					seen[check.expected] = true
				}
			}
		}
	}
	// Construct one concrete candidate, then check every predicate including
	// exclusions. Failure to construct one is not proof of a strong test.
	v := strings.Join(required, "\n")
	if fixed != nil {
		v = *fixed
	}
	return v, v != "" && acceptsAll(group, v)
}
