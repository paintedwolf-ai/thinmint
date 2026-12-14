package analyze

import (
	"fmt"
	"sort"
)

type member struct {
	c candidate
	o observation
}

func assess(r *Report, groups map[string][]member, c candidate) {
	all := !c.u.skipped
	membership := true
	for _, o := range c.observations {
		all = all && o.thin
		membership = membership && (o.id == "T101" || o.id == "T201" || o.id == "T301")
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
			if membership && o.id == "T201" {
				verdict = "membership-only"
			}
			r.Findings = append(r.Findings, c.finding(o, verdict))
		}
		if o.shape != "" && o.e.name != "condition" {
			k := c.u.lang + "\x00" + o.shape
			groups[k] = append(groups[k], member{c, o})
		}
	}
}
func clusters(r *Report, groups map[string][]member) {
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
		for _, m := range distinct {
			emit("T402", exact[m.o.key])
		}
		emit("T403", distinct)
	}
}
