package lifecycle

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// program is what discovery asks the resolver.
type program interface {
	Identity(syntax.Node) resolve.Identity
	Functions(syntax.Node) ([]syntax.Node, bool)
	Constant(syntax.Node) (resolve.Constant, bool)
	Tree(path string) (*syntax.Tree, bool)
	Lineage(class syntax.Node) (classes []syntax.Node, outside []resolve.Base)
	Declares(class syntax.Node) []syntax.Node
}

// tables is what discovery asks the framework tables.
type tables interface {
	Row(surface string, id resolve.Identity, runners ...string) (frameworks.Match, bool)
	Link(surface, chain, name string) (frameworks.Match, bool)
	Registrations(surface string) []frameworks.Match
}

// Discover returns the tests of a file in source order, and the declarations
// that may be tests.
func Discover(p *resolve.Program, set *frameworks.Set, t *syntax.Tree) ([]*Test, []Unclassified) {
	return discover(p, set, t)
}

func discover(p program, set tables, t *syntax.Tree) ([]*Test, []Unclassified) {
	e := &engine{program: p, tables: set, scopes: map[syntax.Node]*scope{}, byName: map[string][]provision{}}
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

type engine struct {
	program
	tables
	scopes       map[syntax.Node]*scope // files and classes, also those of other files
	byName       map[string][]provision // by surface
	found        []*found
	unclassified []Unclassified
	focused      []*focus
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
	direct bool // an item of a suite's own body
}

func surface(n syntax.Node) string { return n.Tree().Surface().Name }
