// Package index holds the source files of one revision and says which of them an
// answer depends on.
package index

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxFile = 4 << 20

// Index holds the files of one revision. It is safe for concurrent use.
type Index struct {
	set     *frameworks.Set
	tracked []string

	mu      sync.Mutex
	trees   map[string]*syntax.Tree
	support map[string][]byte
	files   *resolve.Files // nil until asked for, and after a support file came
}

// New returns an index for a revision that has the tracked paths. A nil set
// means the built-in tables.
func New(tracked map[string]bool, set *frameworks.Set) *Index {
	if set == nil {
		set = frameworks.Builtin()
	}
	x := &Index{set: set, trees: map[string]*syntax.Tree{}, support: map[string][]byte{}}
	for path, is := range tracked {
		if is {
			x.tracked = append(x.tracked, path)
		}
	}
	slices.Sort(x.tracked)
	return x
}

// Add reads one file. A file that is neither source nor support is ignored. One
// that cannot be read stays unknown, and so does what it may declare.
func (x *Index) Add(path string, data []byte) error {
	if len(data) > maxFile {
		return fmt.Errorf("file exceeds %d MiB", maxFile>>20)
	}
	if resolve.Support(path) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.support[path], x.files = data, nil
		return nil
	}
	s, ok := language.ForPath(path)
	if !ok {
		return nil
	}
	t, err := syntax.Parse(path, s, data)
	if err != nil {
		return err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.trees[path] = t
	return nil
}

// Reuse takes a file from the index of another revision, in which it has the
// same content, and reports whether it was there. A tree says only what its own
// file says, so it is the same in both. Nothing that depends on another file is
// taken along.
func (x *Index) Reuse(from *Index, path string) bool {
	if from == nil || from == x {
		return false
	}
	from.mu.Lock()
	t, parsed := from.trees[path]
	data, supports := from.support[path]
	from.mu.Unlock()
	x.mu.Lock()
	defer x.mu.Unlock()
	if parsed {
		x.trees[path] = t
	}
	if supports {
		x.support[path], x.files = data, nil
	}
	return parsed || supports
}

// HasParseError reports whether a part of the file could not be parsed.
func (x *Index) HasParseError(path string) bool {
	x.mu.Lock()
	t := x.trees[path]
	x.mu.Unlock()
	return t != nil && len(t.Losses()) > 0
}

// Lowerer returns the function that gives the tests of a file. It answers from
// the files that the index has now.
func (x *Index) Lowerer() func(path string) []*graph.Test {
	x.mu.Lock()
	trees, support := maps.Clone(x.trees), maps.Clone(x.support)
	x.mu.Unlock()
	var unread []string
	for _, path := range x.tracked {
		if _, ok := language.ForPath(path); ok && trees[path] == nil {
			unread = append(unread, path)
		}
	}
	p := resolve.New(slices.Collect(maps.Values(trees)), support, x.set, unread)
	l := lower.New(p, x.set)
	return func(path string) []*graph.Test {
		if trees[path] == nil {
			return nil
		}
		var out []*graph.Test
		tests, _ := lifecycle.Discover(p, x.set, trees[path])
		for _, t := range tests {
			out = append(out, l.Tests(t)...)
		}
		return out
	}
}
