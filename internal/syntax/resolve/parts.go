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

// The parts of one query share a lifetime and a single allocation.
type queryBundle struct {
	query     query
	asker     asker
	solver    solver
	kinship   kinship
	importing importing
	reopening reopening
	naming    naming
}

func (p *Program) query() *query {
	b := &queryBundle{solver: solverFor(&p.answers)}
	b.asker = asker{Program: p, solver: &b.solver, to: &b.query}
	b.kinship = kinship{asker: &b.asker, naming: &b.naming, reopening: &b.reopening}
	b.importing = importing{asker: &b.asker, naming: &b.naming}
	b.reopening = reopening{asker: &b.asker, importing: &b.importing, kinship: &b.kinship, naming: &b.naming}
	b.naming = naming{asker: &b.asker, importing: &b.importing, kinship: &b.kinship, reopening: &b.reopening}
	b.query = query{&b.asker, &b.kinship, &b.importing, &b.reopening, &b.naming}
	return &b.query
}

func (q *query) established(n syntax.Node) Identity { return typing{q}.established(n) }
