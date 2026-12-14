package analyze

import (
	"fmt"
	"slices"
	"sort"
)

type member struct {
	c candidate
	o observation
}

func assess(r *Report, groups map[string][]member, c candidate) {
	assessFamilies(r, c)
	all := !c.u.skipped
	family := ""
	for i, o := range c.observations {
		all = all && o.thin
		rule := c.catalog.Rules[o.id]
		if rule == nil || o.gated || (i > 0 && rule.Family != family) {
			family = ""
		} else if i == 0 {
			family = rule.Family
		}
	}
	for _, o := range c.observations {
		if o.id != "" {
			verdict := "observation"
			if o.thin {
				verdict = "thin-assertion"
				if all && !c.unknown {
					verdict = "thin-test"
				}
			}
			if family != "" && c.catalog.Rules[o.id].Standalone {
				verdict = family + "-only"
			}
			r.Findings = append(r.Findings, c.finding(o, verdict))
		}
		if o.shape != "" && o.e.name != "condition" {
			k := c.u.lang + "\x00" + o.shape
			groups[k] = append(groups[k], member{c, o})
		}
	}
}
func (catalog *Catalog) clusters(r *Report, groups map[string][]member) {
	var keys []string
	for k, g := range groups {
		if len(g) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		exact := map[string][]member{}
		var distinct []member
		for _, m := range g {
			v := m.o.key
			if len(exact[v]) == 0 {
				distinct = append(distinct, m)
			}
			exact[v] = append(exact[v], m)
		}
		emit := func(id string, v []member) {
			if len(v) < 2 {
				return
			}
			m := v[0]
			o := m.o
			o.id = id
			tests := map[*unit]bool{}
			for _, item := range v {
				tests[item.c.u] = true
			}
			if len(tests) < 2 {
				return
			}
			o.detail = fmt.Sprintf("%d tests share this operator and call syntax. Check symbol identities and setup.", len(tests))
			x := m.c.finding(o, "cluster")
			for _, other := range v[1:] {
				x.Related = append(x.Related, where(other.o.e.at)+" "+other.c.u.name+" "+other.o.key)
			}
			r.Findings = append(r.Findings, x)
		}
		for _, rule := range catalog.scopes["cluster"] {
			switch rule.Group {
			case "exact":
				for _, m := range distinct {
					emit(rule.ID, exact[m.o.key])
				}
			case "variants":
				emit(rule.ID, distinct)
			}
		}
	}
}

// Match a collection of assertion rules on one syntactic subject. A direct
// property or zero-argument method retains its receiver as the subject.
func assessFamilies(r *Report, c candidate) {
	if c.u.skipped || len(c.observations) == 0 {
		return
	}
	subject := c.observations[0].subject
	if subject == "" {
		return
	}
	seen := map[string]bool{}
	for _, o := range c.observations {
		if o.subject != subject || o.id == "" {
			return
		}
		seen[o.id] = true
	}
rules:
	for _, rule := range c.catalog.scopes["family"] {
		for id := range seen {
			if !slices.Contains(rule.All, id) {
				continue rules
			}
		}
		for _, id := range rule.Require {
			if !seen[id] {
				continue rules
			}
		}
		// Lead with the predicate that observes the most operands.
		lead := 0
		for i, x := range c.observations {
			if len(x.e.args) > len(c.observations[lead].e.args) {
				lead = i
			}
		}
		o := c.observations[lead]
		o.id = rule.ID
		o.detail = fmt.Sprintf("%s All %d recognized checks refer to %s.", rule.Risk, c.checks, subject)
		f := c.finding(o, "family")
		for i, x := range c.observations {
			if i == lead {
				continue
			}
			f.Related = append(f.Related, where(x.e.at)+" "+x.e.expr)
		}
		r.Findings = append(r.Findings, f)
	}
}
