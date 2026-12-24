package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// kinship says what classes inherit, have and are given from outside.
type kinship struct {
	*asker
	naming    *naming
	reopening *reopening
}

// importing says what files, modules and packages give, and what loading a file does.
type importing struct {
	*asker
	naming *naming
}

// reopening finds names where every file can open the classes of the others.
type reopening struct {
	*asker
	importing *importing
	kinship   *kinship
	naming    *naming
}

// naming finds the declaration that a name has at its place, and the values it was
// given.
type naming struct {
	*asker
	importing *importing
	kinship   *kinship
	reopening *reopening
}

// query passes a question to the part that answers it.
type query struct {
	*asker
	*kinship
	*importing
	*reopening
	*naming
}

type queryBundle struct {
	q query
	a asker
	s solver
	k kinship
	i importing
	r reopening
	n naming
}

func (p *Program) query() *query {
	b := &queryBundle{}
	b.s.store = &p.answers
	b.s.low = nobody
	b.a.Program = p
	b.a.solver = &b.s
	b.a.to = &b.q
	b.k.asker, b.k.naming, b.k.reopening = &b.a, &b.n, &b.r
	b.i.asker, b.i.naming = &b.a, &b.n
	b.r.asker, b.r.importing, b.r.kinship, b.r.naming = &b.a, &b.i, &b.k, &b.n
	b.n.asker, b.n.importing, b.n.kinship, b.n.reopening = &b.a, &b.i, &b.k, &b.r
	b.q = query{&b.a, &b.k, &b.i, &b.r, &b.n}
	return &b.q
}

func (q *query) established(n syntax.Node) Identity { return typing{q}.established(n) }
