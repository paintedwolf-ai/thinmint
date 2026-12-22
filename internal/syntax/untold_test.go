package syntax

import (
	"maps"
	"slices"
	"strings"
)

// gRule is a rule as a grammar module states it.
type gRule struct {
	Type    string
	Name    string
	Value   any
	Named   bool
	Content *gRule
	Members []*gRule
}

type gFile struct {
	Rules     map[string]*gRule
	Inline    []string
	Externals []*gRule
}

// machine is the automaton of one kind. An edge has a token that nothing
// accounts for, the labels of what may stand there, or neither.
type machine struct {
	g     *gFile
	edges [][]gEdge
	open  []string
	known accounted
	lost  bool // it is too large to decide
}

// accounted holds the tokens of a kind that a mapping reads or ignores. A field
// that is read has every token in it.
type accounted struct{ read, fields, ignored map[string]bool }

type gEdge struct {
	to     int
	token  string
	labels []string
}

func (g *gFile) hidden(name string) bool {
	return strings.HasPrefix(name, "_") || slices.Contains(g.Inline, name)
}

func bare(r *gRule) *gRule {
	for r.Content != nil && (strings.HasPrefix(r.Type, "PREC") || r.Type == "TOKEN" || r.Type == "IMMEDIATE_TOKEN" || r.Type == "RESERVED") {
		r = r.Content
	}
	return r
}

// units returns the children that a rule can be, if it is always exactly one.
func (g *gFile) units(r *gRule, field string, open []string) ([]string, bool) {
	switch r = bare(r); r.Type {
	case "SYMBOL":
		body := g.Rules[r.Name]
		if !g.hidden(r.Name) {
			return []string{field + ":" + r.Name}, true
		}
		if body == nil || slices.Contains(open, r.Name) {
			return nil, false
		}
		return g.units(body, field, append(open, r.Name))
	case "ALIAS":
		if r.Named {
			return []string{field + ":" + r.Value.(string)}, true
		}
	case "FIELD":
		return g.units(r.Content, r.Name, open)
	case "CHOICE":
		var out []string
		for _, m := range r.Members {
			u, ok := g.units(m, field, open)
			if !ok {
				return nil, false
			}
			out = append(out, u...)
		}
		slices.Sort(out)
		return slices.Compact(out), true
	}
	return nil, false
}

func (m *machine) state() int             { m.edges = append(m.edges, nil); return len(m.edges) - 1 }
func (m *machine) edge(from int, e gEdge) { m.edges[from] = append(m.edges[from], e) }

// token adds an edge for a token. One that is read tells two nodes apart as a
// child does, and one that is ignored may differ.
func (m *machine) token(from, to int, text, field string) {
	switch {
	case m.known.read[text] || m.known.fields[field]:
		m.edge(from, gEdge{to: to, labels: []string{field + ":'" + text + "'"}})
	case m.known.ignored[text] || strings.Trim(text, "\x00\r\n") == "":
		m.edge(from, gEdge{to: to})
	default:
		m.edge(from, gEdge{to: to, token: text})
	}
}

func (m *machine) add(r *gRule, field string, from, to int) {
	if len(m.edges) > 4000 {
		m.lost = true
		return
	}
	if u, ok := m.g.units(r, field, nil); ok {
		m.edge(from, gEdge{to: to, labels: u})
		return
	}
	token := r.Type == "TOKEN" || r.Type == "IMMEDIATE_TOKEN"
	r = bare(r)
	if token && r.Type != "STRING" {
		m.edge(from, gEdge{to: to}) // text without a node of its own
		return
	}
	switch r.Type {
	case "BLANK", "PATTERN":
		m.edge(from, gEdge{to: to})
	case "STRING":
		m.token(from, to, r.Value.(string), field)
	case "FIELD":
		m.add(r.Content, r.Name, from, to)
	case "ALIAS":
		m.token(from, to, r.Value.(string), field)
	case "SYMBOL":
		body := m.g.Rules[r.Name]
		if body == nil {
			m.edge(from, gEdge{to: to}) // an external token without a name
			return
		}
		if slices.Contains(m.open, r.Name) {
			m.edge(from, gEdge{to: to, labels: []string{field + ":" + r.Name}})
			return
		}
		m.open = append(m.open, r.Name)
		m.add(body, field, from, to)
		m.open = m.open[:len(m.open)-1]
	case "SEQ":
		for i, x := range r.Members {
			next := to
			if i < len(r.Members)-1 {
				next = m.state()
			}
			m.add(x, field, from, next)
			from = next
		}
	case "CHOICE":
		for _, x := range r.Members {
			m.add(x, field, from, to)
		}
	case "REPEAT", "REPEAT1":
		a, b := m.state(), m.state()
		m.edge(from, gEdge{to: a})
		m.add(r.Content, field, a, b)
		m.edge(b, gEdge{to: a})
		m.edge(b, gEdge{to: to})
		if r.Type == "REPEAT" {
			m.edge(from, gEdge{to: to})
		}
	default:
		panic(r.Type)
	}
}

func meet(a, b []string) bool {
	for _, x := range a {
		if _, ok := slices.BinarySearch(b, x); ok {
			return true
		}
	}
	return false
}

// telling returns the tokens whose number can differ between two nodes that
// have the same named children in the same fields.
func (m *machine) telling() []string {
	n := len(m.edges)
	type step struct {
		to   int
		tok  string
		sign int
	}
	next := func(at int) (out []step) {
		p, q := at/n, at%n
		for _, e := range m.edges[p] {
			if e.labels == nil {
				out = append(out, step{e.to*n + q, e.token, 1})
				continue
			}
			for _, f := range m.edges[q] {
				if f.labels != nil && meet(e.labels, f.labels) {
					out = append(out, step{to: e.to*n + f.to})
				}
			}
		}
		for _, f := range m.edges[q] {
			if f.labels == nil {
				out = append(out, step{p*n + f.to, f.token, -1})
			}
		}
		return out
	}
	start, end := 0, n+1 // both runs at state 0, both at state 1
	seen, back := map[int]bool{start: true}, map[int][]int{}
	for todo := []int{start}; len(todo) > 0; {
		at := todo[0]
		todo = todo[1:]
		for _, s := range next(at) {
			back[s.to] = append(back[s.to], at)
			if !seen[s.to] {
				seen[s.to] = true
				todo = append(todo, s.to)
			}
		}
		if len(seen) > 3_000_000 {
			m.lost = true
			return nil
		}
	}
	live := map[int]bool{end: true}
	for todo := []int{end}; len(todo) > 0; {
		at := todo[0]
		todo = todo[1:]
		for _, p := range back[at] {
			if !live[p] {
				live[p] = true
				todo = append(todo, p)
			}
		}
	}
	found := map[string]bool{}
	sum := map[int]map[string]int{start: {}}
	differ := func(a, b map[string]int) {
		for _, x := range []map[string]int{a, b} {
			for t := range x {
				if a[t] != b[t] {
					found[t] = true
				}
			}
		}
	}
	for todo := []int{start}; len(todo) > 0; {
		at := todo[0]
		todo = todo[1:]
		for _, s := range next(at) {
			if !live[s.to] {
				continue
			}
			now := sum[at]
			if s.tok != "" && !found[s.tok] {
				now = make(map[string]int, len(sum[at])+1)
				maps.Copy(now, sum[at])
				now[s.tok] += s.sign
			}
			if old, ok := sum[s.to]; ok {
				differ(old, now)
				continue
			}
			sum[s.to] = now
			todo = append(todo, s.to)
		}
	}
	differ(sum[end], nil)
	return slices.Sorted(maps.Keys(found))
}

// bodies returns what each kind can be. An alias gives a kind another body.
func (g *gFile) bodies() map[string][]*gRule {
	out := map[string][]*gRule{}
	var walk func(r *gRule)
	walk = func(r *gRule) {
		if r == nil {
			return
		}
		if c := r.Content; r.Type == "ALIAS" && r.Named {
			if c = bare(c); c.Type == "SYMBOL" {
				c = g.Rules[c.Name]
			}
			if c != nil {
				out[r.Value.(string)] = append(out[r.Value.(string)], c)
			}
		}
		walk(r.Content)
		for _, m := range r.Members {
			walk(m)
		}
	}
	for name, r := range g.Rules {
		if !g.hidden(name) {
			out[name] = append(out[name], r)
		}
		walk(r)
	}
	return out
}

// untold returns the tokens of a kind that known leaves out and that tell two
// nodes of the kind apart. It is false if that cannot be decided.
func (g *gFile) untold(kind string, bodies []*gRule, known accounted) ([]string, bool) {
	m := &machine{g: g, open: []string{kind}, known: known}
	from, to := m.state(), m.state()
	for _, r := range bodies {
		m.add(r, "", from, to)
	}
	out := m.telling()
	return out, !m.lost
}
