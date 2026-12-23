package lifecycle

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// program is what discovery asks the resolver.
type program interface {
	checks.Names
	Tree(path string) (*syntax.Tree, bool)
	Trees() []*syntax.Tree
	Lineage(class syntax.Node) (classes []syntax.Node, outside []resolve.Base, assumed []resolve.Assumption)
	Declares(class syntax.Node) []syntax.Node
	Type(n syntax.Node) resolve.Identity
	Dependencies(path string) []string
	Named(of resolve.Identity, name string) resolve.Identity
	Path(at syntax.Node, text string) resolve.Identity
}

// Scan finds the tests of a program. It reads each file once and is safe for use
// by several goroutines.
type Scan struct {
	program program
	set     *frameworks.Set
	support map[string][]byte

	mu    sync.Mutex
	files map[*syntax.Tree]*file
	calls map[*syntax.Tree]*launching

	patches map[string]func() []Patch // by surface
}

// New prepares a scan. support has the files that are not source, with nil for
// a configuration of a runner that could not be read, and otherwise as for the
// resolver.
func New(p *resolve.Program, set *frameworks.Set, support map[string][]byte) *Scan {
	return newScan(p, set, support)
}

func newScan(p program, set *frameworks.Set, support map[string][]byte) *Scan {
	return &Scan{program: p, set: set, support: support, files: map[*syntax.Tree]*file{}, calls: map[*syntax.Tree]*launching{}, patches: map[string]func() []Patch{}}
}

// file is what the walk of one file found.
type file struct {
	once     sync.Once
	tests    []*Test
	open     []Unclassified
	prepares []syntax.Node // its hooks and providers
	named    bool          // its path is one that a runner reads
	patches  []Patch       // that last longer than a test
	err      error
}

// Discover returns the tests of a file in source order, and the declarations
// that may be tests. With an error nothing is known of the file, which is not
// the same as a file without tests. It must be reported as not read.
//
// A test in source that the parser did not understand is not found. The caller
// has those places from Losses of the tree.
func (s *Scan) Discover(t *syntax.Tree) (tests []*Test, open []Unclassified, err error) {
	f := s.file(t)
	return f.tests, f.open, f.err
}

func (s *Scan) file(t *syntax.Tree) *file {
	s.mu.Lock()
	f := s.files[t]
	if f == nil {
		f = &file{}
		s.files[t] = f
	}
	s.mu.Unlock()
	f.once.Do(func() { s.read(f, t) })
	return f
}

func (s *Scan) read(f *file, t *syntax.Tree) {
	defer func() {
		if r := recover(); r != nil {
			f.tests, f.open, f.err = nil, nil, fmt.Errorf("%s: finding tests failed: %v", t.Path(), r)
		}
	}()
	e := &engine{
		reader: &reader{program: s.program, Set: s.set, byName: map[string][]provision{}, searches: map[string][]string{}, calls: map[string]map[string]bool{}},
		scopes: map[syntax.Node]*scope{},
		scan:   s,
	}
	e.project = newProject(s.program, s.set, s.support, e.constantText)
	top := e.file(t)
	e.walk(t.Root(), place{scope: top, mark: top.mark.and(top.flag)})
	out := make([]*Test, len(e.found))
	made := map[*found]*Test{}
	for i, one := range e.found {
		out[i] = e.assemble(one)
		out[i].Parent = made[one.parent]
		made[one] = out[i]
	}
	f.tests, f.open, f.prepares, f.named = out, e.unclassified, e.prepares(t), e.namedForTests(t)
	f.patches = e.outlasting(t, out)
}

// reader says what the rows make of a place in the source. It knows no tests.
type reader struct {
	program
	*frameworks.Set
	project  *project
	byName   map[string][]provision     // by surface
	searches map[string][]string        // by surface, the files around a test that can hold its providers
	calls    map[string]map[string]bool // by surface, the names that register when called
	relied   []resolve.Assumption       // what the constants read since gather started rely on
}

// engine collects the tests of a file with their scopes.
type engine struct {
	*reader
	scan         *Scan
	scopes       map[syntax.Node]*scope // files and classes, also those of other files
	found        []*found
	unclassified []Unclassified
	focused      []*focus
	launches     map[syntax.Node][]resolve.Assumption // the classes that a call runs as a suite, with what finding that relies on, nil until one is asked for
}

// found is a registered test before its surroundings are known in full.
type found struct {
	role
	place
	decl   syntax.Node
	body   callable
	others []role // the other roles on the same declaration or chain
	gaps   []Gap

	noRows  bool // it has rows that cannot be read
	helpers int  // the calls that it and its subtests were followed into
	cut     bool // some more were not
}

// place is where the walk is.
type place struct {
	scope  *scope
	mark   mark          // what decides whether this place is reached
	loops  []syntax.Node // the loops around it since the last suite or test
	parent *found
	calls  []syntax.Node // the functions of the tree that the test called to get here
	via    []syntax.Node // the calls of them
	direct bool          // an item of a suite's own body
	inBody bool          // inside the body of a test, and not of a suite in it
}

func surface(n syntax.Node) string { return n.Tree().Surface().Name }
