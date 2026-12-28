package lifecycle

import (
	"fmt"
	"io/fs"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// program is what discovery asks the resolver.
type program interface {
	HoldsCall(resolve.Identity, syntax.Node, bool) (bool, []resolve.Assumption)
	LibraryMember(syntax.Node) resolve.LibraryRole
	checks.Names
	Entries(syntax.Node) (resolve.Constant, bool)
	Tree(path string) (*syntax.Tree, bool)
	Lineage(class syntax.Node) (classes []syntax.Node, outside []resolve.Base, assumed []resolve.Assumption)
	Declares(class syntax.Node) []syntax.Node
	Rebindings(root syntax.Node) map[syntax.Node]bool
	Type(n syntax.Node) resolve.Identity
	Visible(surface string) []*syntax.Tree
	TestWrites([]syntax.Node) (map[resolve.Binding]bool, bool)
	Named(of resolve.Identity, name string) resolve.Identity
	Path(at syntax.Node, text string) resolve.Identity
}

// Scan finds the tests of a program. It reads each file once and is safe for use
// by several goroutines.
type Scan struct {
	program  program
	forFile  func(*syntax.Tree) program
	set      *frameworks.Set
	support  map[string][]byte
	settings map[string]options

	code      sync.Map // syntax node to test-code membership in this scan
	shared    sync.Map // hook body or provider declaration to possible subsequent writes
	wildcards sync.Map // module and provider name to its declaration lookup
	mu        sync.Mutex
	files     map[*syntax.Tree]*file
	sights    map[string]*sight // by surface
}

// New prepares a scan. support has the files that are not source, as for the
// resolver.
func New(p *resolve.Program, set *frameworks.Set, support map[string][]byte) *Scan {
	return newScan(p, func(t *syntax.Tree) program { return p.ForDiscovery(t) }, set, support)
}

func newScan(p program, forFile func(*syntax.Tree) program, set *frameworks.Set, support map[string][]byte) *Scan {
	settings := map[string]options{}
	for name, data := range support {
		if set.Configures(name) {
			o, ok := readOptions(name, data)
			if !ok || data == nil {
				o = options{}
			}
			settings[name] = o
		}
	}
	return &Scan{
		program: p, forFile: forFile, set: set, support: support, settings: settings,
		files: map[*syntax.Tree]*file{}, sights: map[string]*sight{},
	}
}

// file is what the walk of one file found.
type file struct {
	once     sync.Once
	tests    []*Test
	open     []Unclassified
	prepares []syntax.Node // its hooks and providers
	named    bool          // its path is one that a runner reads
	selected bool          // candidate under a configurable file convention
	excluded bool          // every configurable file convention ruled it out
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
			f.tests, f.open, f.err = nil, nil, &fs.PathError{Op: "discover", Path: t.Path(), Err: fmt.Errorf("finding tests failed: %v", r)}
		}
	}()
	e := &engine{
		reader: s.newReader(s.forFile(t)),
		scopes: map[syntax.Node]*scope{},
		scan:   s,
	}
	if !s.sight(t).mayCall {
		e.noCalls = t
	}
	e.project = newProject(s, e.constantText)
	e.rebound = e.Rebindings(t.Root())
	top := e.file(t)
	e.walk(t.Root(), place{scope: top, mark: top.mark.and(top.flag)})
	out := make([]*Test, len(e.found))
	for i, one := range e.found {
		out[i] = e.assemble(one)
	}
	f.tests, f.open, f.prepares = out, e.unclassified, e.prepares(t)
	e.classifyPath(t.Path(), t.Surface().Name, f)
}

// reader says what the rows make of a place in the source. It knows no tests.
type reader struct {
	program
	*frameworks.Set
	project    *project
	byName     map[string][]provision     // by surface
	searches   map[string][]string        // by surface, the files around a test that can hold its providers
	calls      map[string]map[string]bool // by surface, the names that register when called
	tableTypes map[syntax.Node][32]byte
	relied     []resolve.Assumption // what the constants read since gather started rely on
}

// engine collects the tests of a file with their scopes.
type engine struct {
	*reader
	scan         *Scan
	noCalls      *syntax.Tree           // only this tree is known to have no call registrations
	scopes       map[syntax.Node]*scope // files and classes, also those of other files
	rebound      map[syntax.Node]bool
	found        []*found
	unclassified []Unclassified
	focused      []*focus
}

type excludedCalls map[syntax.Node][][]syntax.Node

// found is a registered test before its surroundings are known in full.
type found struct {
	test *Test
	role
	place
	decl   syntax.Node
	body   callable
	others []role // the other roles on the same declaration or chain
	gaps   []Gap

	excluded excludedCalls
	made     []syntax.Node // the parameters that hold values the framework makes
	helpers  int           // the calls that it and its subtests were followed into
	cut      bool          // some more were not
}

// place is where the walk is.
type place struct {
	scope       *scope
	mark        mark        // what decides whether this place is reached
	loops       []iteration // the loops around it since the last suite or test
	parent      *found
	calls       []syntax.Node // the functions of the tree that the test called to get here
	via         []syntax.Node // the calls of them
	direct      bool          // an item of a suite's own body
	provisional bool          // a registration inside a literal a test might never invoke
	inBody      bool          // inside the body of a test, and not of a suite in it
}

func surface(n syntax.Node) string { return n.Tree().Surface().Name }
