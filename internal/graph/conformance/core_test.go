package conformance_test

import (
	"fmt"
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// finished lists the live surfaces whose obligations must hold.
var finished = func() map[string]bool {
	waiting := map[string]bool{}
	for _, w := range language.Waiting() {
		waiting[w.Name] = true
	}
	out := map[string]bool{}
	for _, s := range language.Surfaces() {
		if !waiting[s.Name] {
			out[s.Name] = true
		}
	}
	return out
}()

// reading is what lowering gave for the files of one case.
type reading struct {
	tests        map[string][]*graph.Test
	unclassified int
}

func readCore(files map[string]string) (*reading, error) {
	var trees []*syntax.Tree
	support := map[string][]byte{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		surface, ok := language.ForPath(path)
		if !ok {
			support[path] = []byte(files[path])
			continue
		}
		tree, err := syntax.Parse(path, surface, []byte(files[path]))
		if err != nil {
			return nil, err
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	program := resolve.New(trees, support, set, nil)
	scan := lifecycle.New(program, set, support)
	l := lower.New(program, set, scan)
	out := &reading{tests: map[string][]*graph.Test{}}
	for _, tree := range trees {
		tests, open, err := l.File(tree)
		if err != nil {
			return nil, err
		}
		out.unclassified += len(open)
		for _, t := range tests {
			if len(t.Unknowns) == 0 && slices.ContainsFunc(t.Paths, func(p *graph.Path) bool { return p.Unknown }) {
				return nil, fmt.Errorf("%s: a path of %s is unknown without a reason", tree.Path(), t.Path)
			}
		}
		if len(tests) > 0 {
			out.tests[tree.Path()] = tests
		}
	}
	return out, nil
}
