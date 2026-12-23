package lifecycle

import (
	"path"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// sight is what the files that a surface can name say together. It is the same
// for each of them, so a scan reads it once.
type sight struct {
	trees    []*syntax.Tree
	beside   map[string][]*syntax.Tree                      // by directory
	launches answered[map[syntax.Node][]resolve.Assumption] // the classes that a call runs as a suite, with what finding that relies on

	helpers answered[map[string]resolve.Assumes] // the files that only tests may import, and what calling one production relies on

	mu    sync.Mutex
	marks map[*frameworks.MarkReaders]*answered[markReads]
}

// answered is what the first who asks finds.
type answered[T any] struct {
	once   sync.Once
	answer T
	failed any
}

func (s *answered[T]) get(find func() T) T {
	s.once.Do(func() {
		defer func() { s.failed = recover() }()
		s.answer = find()
	})
	if s.failed != nil {
		panic(s.failed) // no file may take what was not read for an answer
	}
	return s.answer
}

// sight returns what the files say that a tree can name.
func (s *Scan) sight(t *syntax.Tree) *sight {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := t.Surface().Name
	out := s.sights[name]
	if out == nil {
		out = &sight{trees: s.program.Visible(name), beside: map[string][]*syntax.Tree{}, marks: map[*frameworks.MarkReaders]*answered[markReads]{}}
		for _, one := range out.trees {
			dir := path.Dir(one.Path())
			out.beside[dir] = append(out.beside[dir], one)
		}
		s.sights[name] = out
	}
	return out
}

// marksReadBy lists the marks that the code looks at.
func (s *sight) marksReadBy(by *frameworks.MarkReaders, find func() markReads) markReads {
	s.mu.Lock()
	one := s.marks[by]
	if one == nil {
		one = &answered[markReads]{}
		s.marks[by] = one
	}
	s.mu.Unlock()
	return one.get(find)
}
