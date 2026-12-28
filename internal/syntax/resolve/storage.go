package resolve

import (
	"reflect"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type answerStore struct {
	sync.Map
	peer *sync.Map

	tree   *syntax.Tree
	shared *answerStore
}

// ForDiscovery keeps identity and type answers for t only for the lifetime
// of its file reader. Other files, imports and bindings use the program store.
func (p *Program) ForDiscovery(t *syntax.Tree) *Program {
	return &Program{
		linkedState: p.linkedState,
		answers:     answerStore{tree: t, shared: &p.answers, peer: p.answers.peer},
	}
}

func (s *answerStore) owner(key any) *answerStore {
	if s.shared != nil {
		if a, ok := key.(ask); !ok || a.node.Tree() != s.tree {
			return s.shared
		}
	}
	return s
}

// ShareAnswers allows an independently solved question to reuse identical
// immutable storage. Attach and release only between batches of queries on p.
func (p *Program) ShareAnswers(base *Program) func() {
	p.answers.peer = &base.answers.Map
	return func() { p.answers.peer = nil }
}

// A compact answer can name one route without extra evidence or a circle.
// Its cost still applies when another question uses it.
type compactAnswer struct {
	scalarAnswer
	members []string
}

type scalarAnswer struct {
	decl         syntax.Node
	binding      Binding
	reason       string
	module       string
	style        style
	steps, depth int
	outcome      Outcome
	from         origin
	flags        identityFlags
}

func (store *answerStore) stored(key any, f final) any {
	id := f.id
	s := scalarAnswer{
		decl: id.Decl, binding: id.Binding, reason: id.Reason,
		module: id.Module, style: id.style,
		steps: f.steps, depth: f.depth, outcome: id.Outcome, from: id.from, flags: id.flags,
	}
	// Check the whole remainder so new fields and even non-nil empty slices survive.
	rest := f
	rest.id.Decl, rest.id.Binding, rest.id.Reason = syntax.Node{}, Binding{}, ""
	rest.id.Module, rest.id.Members, rest.id.style = "", nil, style{}
	rest.id.Outcome, rest.id.from, rest.id.flags = 0, 0, 0
	rest.steps, rest.depth = 0, 0
	if !reflect.ValueOf(&rest).Elem().IsZero() {
		return f
	}
	if store.peer != nil && id.Members == nil {
		if box, found := store.peer.Load(key); found {
			if other, ok := box.(compactAnswer); ok && other.members == nil && other.scalarAnswer == s {
				return box
			}
		}
	}
	return compactAnswer{scalarAnswer: s, members: id.Members}
}

func readFinal(value any) final {
	if f, ok := value.(final); ok {
		return f
	}
	s := value.(compactAnswer)
	return final{
		id: Identity{
			Decl: s.decl, Binding: s.binding, Reason: s.reason,
			Module: s.module, Members: s.members, style: s.style,
			Outcome: s.outcome, from: s.from, flags: s.flags,
		},
		steps: s.steps, depth: s.depth,
	}
}
