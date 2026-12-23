package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// asker is what every part of the resolver has: the program, and the questions
// through which one part can lead back to another.
type asker struct {
	*Program
	*solver
	to      answerer
	listing bool         // the heirs of all classes are being listed
	relied  []Assumption // what the outermost answers assume
}

// answerer answers the questions of an asker. Only the asker calls it, so that
// the solver sees each question that may come back to itself.
type answerer interface {
	resolve(n syntax.Node) Identity
	established(n syntax.Node) Identity
	memberIn(of Identity, name string, r role, at syntax.Node) Identity
}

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

func (p *Program) query() *query {
	ask := &asker{Program: p, solver: newSolver(&p.answers)}
	q := &query{ask, &kinship{asker: ask}, &importing{asker: ask}, &reopening{asker: ask}, &naming{asker: ask}}
	ask.to = q
	q.kinship.naming, q.kinship.reopening = q.naming, q.reopening
	q.importing.naming = q.naming
	q.reopening.importing, q.reopening.kinship, q.reopening.naming = q.importing, q.kinship, q.naming
	q.naming.importing, q.naming.kinship, q.naming.reopening = q.importing, q.kinship, q.reopening
	return q
}

func (q *query) established(n syntax.Node) Identity { return typing{q}.established(n) }
