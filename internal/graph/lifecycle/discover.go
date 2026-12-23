package lifecycle

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// program is what discovery asks the resolver.
type program interface {
	checks.Names
	Tree(path string) (*syntax.Tree, bool)
	Lineage(class syntax.Node) (classes []syntax.Node, outside []resolve.Base)
	Declares(class syntax.Node) []syntax.Node
	Type(n syntax.Node) resolve.Identity
	Dependencies(path string) []string
}

// Discover returns the tests of a file in source order, and the declarations
// that may be tests. With an error nothing is known of the file, which is not
// the same as a file without tests. It must be reported as not read. support has
// the files that are not source, as for the resolver.
//
// A test in source that the parser did not understand is not found. The caller
// has those places from Losses of the tree.
func Discover(p *resolve.Program, set *frameworks.Set, support map[string][]byte, t *syntax.Tree) (tests []*Test, open []Unclassified, err error) {
	defer func() {
		if r := recover(); r != nil {
			tests, open, err = nil, nil, fmt.Errorf("%s: finding tests failed: %v", t.Path(), r)
		}
	}()
	tests, open = discover(p, set, support, t)
	return tests, open, nil
}

func discover(p program, set *frameworks.Set, support map[string][]byte, t *syntax.Tree) ([]*Test, []Unclassified) {
	e := &engine{
		reader: &reader{program: p, Set: set, support: support, marks: map[*frameworks.Marks]markReads{}, byName: map[string][]provision{}, calls: map[string]map[string]bool{}},
		scopes: map[syntax.Node]*scope{},
	}
	file := e.file(t)
	e.walk(t.Root(), place{scope: file, mark: file.mark})
	out := make([]*Test, len(e.found))
	made := map[*found]*Test{}
	for i, f := range e.found {
		out[i] = e.assemble(f)
		out[i].Parent = made[f.parent]
		made[f] = out[i]
	}
	return out, e.unclassified
}

// reader says what the rows make of a place in the source. It knows no tests.
type reader struct {
	program
	*frameworks.Set
	support map[string][]byte
	marks   map[*frameworks.Marks]markReads
	byName  map[string][]provision     // by surface
	calls   map[string]map[string]bool // by surface, the names that register when called
}

// engine collects the tests of a file with their scopes.
type engine struct {
	*reader
	scopes       map[syntax.Node]*scope // files and classes, also those of other files
	found        []*found
	unclassified []Unclassified
	focused      []*focus
	launches     map[syntax.Node]bool // the classes that a call runs as a suite, nil until one is asked for
}

// found is a registered test before its surroundings are known in full.
type found struct {
	role
	place
	decl   syntax.Node
	body   callable
	others []role // the other roles on the same declaration or chain
	gaps   []Gap

	noRows bool // it has rows that cannot be read
}

// place is where the walk is.
type place struct {
	scope  *scope
	mark   mark          // what decides whether this place is reached
	loops  []syntax.Node // the loops around it since the last suite or test
	parent *found
	calls  []syntax.Node // the functions of the tree that the test called to get here
	direct bool          // an item of a suite's own body
	inBody bool          // inside the body of a test, and not of a suite in it
}

func surface(n syntax.Node) string { return n.Tree().Surface().Name }
