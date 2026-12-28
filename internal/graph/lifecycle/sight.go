package lifecycle

import (
	"path"
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// sight is what the files that a surface can name say together. It is the same
// for each of them, so a scan reads it once.
type sight struct {
	scan              *Scan
	surface           string
	trees             []*syntax.Tree
	beside            map[string][]*syntax.Tree // by directory
	mayCall, mayYield bool
	launches          func() map[syntax.Node][]resolve.Assumption

	mu    sync.Mutex
	marks map[*frameworks.MarkReaders]func() markReads
}

func (s *Scan) newReader(p program) *reader {
	return &reader{
		program:  p,
		Set:      s.set,
		byName:   map[string][]provision{},
		searches: map[string][]string{},
		calls:    map[string]map[string]bool{},
	}
}

// sight returns what the files say that a tree can name.
func (s *Scan) sight(t *syntax.Tree) *sight {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := t.Surface().Name
	out := s.sights[name]
	if out == nil {
		trees := s.program.Visible(name)
		beside := map[string][]*syntax.Tree{}
		for _, one := range trees {
			dir := path.Dir(one.Path())
			beside[dir] = append(beside[dir], one)
		}
		out = &sight{
			scan:    s,
			surface: name,
			trees:   trees,
			beside:  beside,
			launches: sync.OnceValue(func() map[syntax.Node][]resolve.Assumption {
				return s.newReader(s.program).launchesIn(trees)
			}),
			marks: map[*frameworks.MarkReaders]func() markReads{},
		}
		out.mayCall, out.mayYield = callSupport(s.set, name, trees)
		s.sights[name] = out
	}
	return out
}

// A factory may be imported from another surface. Keep both paths
// open unless all visible files use the same lifecycle tables.
func callSupport(set *frameworks.Set, surface string, trees []*syntax.Tree) (calls, chains bool) {
	if slices.ContainsFunc(trees, func(t *syntax.Tree) bool { return t.Surface().Name != surface }) {
		return true, true
	}
	yields := func(o frameworks.Option[frameworks.LifecycleRow]) bool { return o.Row().Yields != "" }
	for _, table := range set.Tables() {
		if !slices.Contains(table.Surfaces, surface) {
			continue
		}
		for _, rows := range table.Lifecycle {
			for _, r := range rows {
				calls = calls || r.AppliesBy("call")
				if r.Yields != "" || slices.ContainsFunc(r.Options, yields) {
					return true, true
				}
			}
		}
	}
	return calls, false
}

// marksReadBy lists the marks that the code looks at.
func (s *sight) marksReadBy(by *frameworks.MarkReaders) markReads {
	s.mu.Lock()
	read := s.marks[by]
	if read == nil {
		read = sync.OnceValue(func() markReads {
			r := s.scan.newReader(s.scan.program)
			p := newProject(s.scan, r.constantText)
			var out markReads
			c := newCarriers(p, by, s.surface, s.trees)
			for _, one := range s.trees {
				out.add(c.readsIn(one.Root()))
			}
			return out
		})
		s.marks[by] = read
	}
	s.mu.Unlock()
	return read()
}
