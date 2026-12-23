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
	naming    *query
	reopening *query
}

// importing says what files, modules and packages give, and what loading a file does.
type importing struct {
	*asker
	naming *query
}

// query passes a question to the part that answers it.
type query struct {
	*asker
	*kinship
	*importing
}

func (p *Program) query() *query {
	ask := &asker{Program: p, solver: newSolver(&p.answers)}
	q := &query{ask, &kinship{asker: ask}, &importing{asker: ask}}
	ask.to = q
	q.kinship.naming, q.kinship.reopening = q, q
	q.importing.naming = q
	return q
}

func (q *query) established(n syntax.Node) Identity { return typing{q}.established(n) }
