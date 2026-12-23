package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type ask struct {
	node syntax.Node
	typ  bool
}

// visit asks what a file or a module gives for a name, or for a wildcard import.
type visit struct {
	file *file
	node syntax.Node // a module inside the file, or the import
	name string
	role role
	at   syntax.Node // the place that asks, where that can change the answer
}

// asker is what every part of the resolver has: the program, and the questions
// through which one part can lead back to another.
type asker struct {
	*Program
	*solver
	to         answerer
	listing    bool                    // the heirs of all classes are being listed
	relied     []Assumption            // what the outermost answers assume
	reliedSeen map[Assumption]struct{} // lazy index over relied when large
}

func (q *asker) note(more []Assumption) {
	if len(more) == 0 {
		return
	}
	if q.reliedSeen == nil && len(q.relied)+len(more) > linearDedupLimit {
		q.reliedSeen = make(map[Assumption]struct{}, len(q.relied)+len(more))
		for _, a := range q.relied {
			q.reliedSeen[a] = struct{}{}
		}
	}
	if q.reliedSeen != nil {
		for _, a := range more {
			if _, ok := q.reliedSeen[a]; !ok {
				q.reliedSeen[a] = struct{}{}
				q.relied = append(q.relied, a)
			}
		}
		return
	}
	for _, a := range more {
		if !slices.Contains(q.relied, a) {
			q.relied = append(q.relied, a)
		}
	}
}

// answerer answers the questions of an asker. Only the asker calls it, so that
// the solver sees each question that may come back to itself.
type answerer interface {
	resolve(n syntax.Node) Identity
	established(n syntax.Node) Identity
	memberIn(of Identity, name string, r role, at syntax.Node) Identity
}

// once answers a question about one node.
func (q *asker) once(a ask, answer func(syntax.Node) Identity) Identity {
	if !a.node.Valid() {
		return unknown("nothing is written here")
	}
	id := q.answer(a, unknown(itsOwn), func() Identity { return q.placed(answer(a.node)) })
	if len(q.runs) == 0 && id.Outcome != Unknown {
		q.note(id.Assumed)
	}
	return id
}

func (q *asker) identity(n syntax.Node) Identity { return q.once(ask{n, false}, q.to.resolve) }

func (q *asker) typ(n syntax.Node) Identity { return q.once(ask{n, true}, q.to.established) }

func (q *asker) memberOf(of Identity, name string, r role, at syntax.Node) Identity {
	of = q.placed(of)
	return q.placed(q.to.memberIn(of, name, r, at)).through(of, name).assuming(of.Assumed)
}

// shape is the type of a collection, which it states itself or leaves to the
// collection around it. A named type gives what it stands for, if that is a
// list or a map.
func (q *asker) shape(n syntax.Node) syntax.Node {
	if t := n.One(syntax.PartType); t.Valid() {
		return q.underlying(t)
	}
	entry := n.Parent()
	if entry.Kind() != syntax.Entry || entry.Parent().Kind() != syntax.Collection {
		return syntax.Node{}
	}
	t := q.shape(entry.Parent())
	if !t.Valid() {
		return syntax.Node{}
	}
	args := t.All(syntax.PartArguments)
	if len(args) == 0 {
		return syntax.Node{}
	}
	if entry.One(syntax.PartKey) == n {
		return q.underlying(args[0])
	}
	return q.underlying(args[len(args)-1])
}

func (q *asker) underlying(t syntax.Node) syntax.Node {
	for range deepest {
		if t.Attr(syntax.AttrForm) == "pointer" {
			t = first(t.All(syntax.PartArguments))
		}
		if !t.Valid() || t.Attr(syntax.AttrForm) != "named" {
			return t
		}
		id := q.identity(t)
		if id.Outcome != Definite || id.Decl.Kind() != syntax.Class {
			return t
		}
		under := id.Decl.One(syntax.PartUnderlying)
		if !under.Valid() {
			return t
		}
		t = under
	}
	return t
}

// recordType is what declares the fields of a collection: a class or the type
// of a record. It is not Valid for anything else.
func (q *asker) recordType(n syntax.Node) syntax.Node {
	t := n.One(syntax.PartType)
	if !t.Valid() {
		entry := n.Parent()
		if entry.Kind() != syntax.Entry || entry.Parent().Kind() != syntax.Collection || entry.One(syntax.PartKey) == n {
			return syntax.Node{}
		}
		if around := q.shape(entry.Parent()); around.Valid() {
			if args := around.All(syntax.PartArguments); len(args) > 0 {
				t = args[len(args)-1]
			}
		}
	}
	if !t.Valid() || t.Attr(syntax.AttrForm) == "pointer" {
		return syntax.Node{}
	}
	switch t = q.underlying(t); t.Attr(syntax.AttrForm) {
	case "record":
		return t
	case "named":
		if id := q.identity(t); id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
			return id.Decl
		}
	}
	return syntax.Node{}
}
