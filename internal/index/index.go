// Package index holds the source files of one revision and lowers their tests.
package index

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxFile = 4 << 20

// ErrSourceNUL means the parser cannot reliably distinguish text from code.
var ErrSourceNUL = errors.New("source contains a NUL byte")

// Index holds the files of one revision. It is safe for concurrent use.
type Index struct {
	storage *syntax.Storage
	set     *frameworks.Set
	tracked []string

	mu      sync.Mutex
	trees   map[string]*syntax.Tree
	support map[string][]byte
}

// New returns an index for a revision that has the tracked paths. A nil set
// means the built-in tables.
func New(tracked map[string]bool, set *frameworks.Set) *Index {
	return NewWithStorage(tracked, set, syntax.NewStorage(syntax.StorageLimit))
}

// NewWithStorage shares the allowance across revisions and selection probes.
func NewWithStorage(tracked map[string]bool, set *frameworks.Set, storage *syntax.Storage) *Index {
	if set == nil {
		set = frameworks.Builtin()
	}
	x := &Index{storage: storage, set: set, trees: map[string]*syntax.Tree{}, support: map[string][]byte{}}
	for path, is := range tracked {
		if is {
			x.tracked = append(x.tracked, path)
		}
	}
	slices.Sort(x.tracked)
	return x
}

// Reads reports whether a file says something about the code: it is source, maps
// import paths, or configures a runner.
func Reads(path string, set *frameworks.Set) bool {
	if set == nil {
		set = frameworks.Builtin()
	}
	_, source := language.ForPath(path)
	return source || resolve.Support(path) || set.Configures(path)
}

// Add reads one file. A file that is neither source nor support is ignored. One
// that cannot be read stays unknown, and so does what it may declare. A file
// that both configures a runner and is written in a supported language (such as
// conftest.py or vitest.config.ts) is recorded in both roles.
func (x *Index) Add(path string, data []byte) error {
	if len(data) > maxFile {
		return fmt.Errorf("file exceeds %d MiB", maxFile>>20)
	}
	s, source := language.ForPath(path)
	// Recovery at a NUL can promote literal contents to declarations.
	// Reject before a dual-purpose file can be retained as settings.
	if source && bytes.IndexByte(data, 0) >= 0 {
		return ErrSourceNUL
	}
	if resolve.Support(path) || x.set.Configures(path) {
		if err := x.storage.Reserve(uint64(len(data))); err != nil {
			return err
		}
		// Do not retain spare read capacity. A nil slice means unreadable.
		raw := make([]byte, len(data))
		copy(raw, data)
		x.mu.Lock()
		x.support[path] = raw
		x.mu.Unlock()
	}
	if !source {
		return nil
	}
	t, err := x.storage.Parse(path, s, data)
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
		x.support[path] = data
	}
	return parsed || supports
}

// Losses counts the places in a file that the parser did not understand.
func (x *Index) Losses(path string) int {
	x.mu.Lock()
	t := x.trees[path]
	x.mu.Unlock()
	if t == nil {
		return 0
	}
	return t.LossCount()
}

// Revision answers from the files that an index had when it was opened.
type Revision struct {
	program *resolve.Program
	scan    *lifecycle.Scan
	lower   *lower.Lowerer

	mu     sync.Mutex
	failed map[string]error
}

// ShareAnswers shares storage for equal results until both revisions finish.
// Call it before starting discovery on r and release after all workers stop.
func (r *Revision) ShareAnswers(base *Revision) func() {
	return r.program.ShareAnswers(base.program)
}

// Failed returns the files in which thinmint itself failed so far, with the
// cause. The tests that it could still read are in Tests.
func (r *Revision) Failed() map[string]error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.failed)
}

func (r *Revision) fail(path string, err error) error {
	// The caller reports the path separately. Keep any reference to a different file.
	if pe, ok := err.(*fs.PathError); ok && pe.Path == path {
		err = pe.Err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed == nil {
		r.failed = map[string]error{}
	}
	r.failed[path] = err
	return err
}

// Open resolves the files that the index has now.
func (x *Index) Open() *Revision {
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
	settings := maps.Clone(support)
	for _, path := range x.tracked {
		if _, read := support[path]; !read && x.set.Configures(path) {
			settings[path] = nil
		}
	}
	return x.revision(p, settings)
}

// Only trees still in the linked program can participate in discovery. Keep
// the parsed originals in the index for use with other revisions.
func (x *Index) revision(p *resolve.Program, settings map[string][]byte) *Revision {
	scan := lifecycle.New(p, x.set, settings)
	r := &Revision{program: p, scan: scan, lower: lower.New(p, x.set, scan)}
	for path, why := range p.Failed() {
		r.fail(path, errors.New(why))
	}
	return r
}

// UnreadSettings lists the configuration files of a runner that were not
// understood.
func (r *Revision) UnreadSettings() []string { return r.scan.UnreadSettings() }

// Code says whether a file holds test code.
type Code struct {
	Tests, Known bool
	Convention   bool              // candidate under a configurable file convention
	Excluded     bool              // ruled out by all configurable file conventions
	Why          string            // what kept the file or any declaration in it from being known
	Discovered   int               // resolved test declarations discovered in this file
	OpenSites    map[string]string // declaration span -> reason for unsettled discoveries in this file

	Registrations []*lifecycle.Test // read-only, borrowed from discovery
}

func settled(t *lifecycle.Test) bool {
	return !t.Provisional && !t.RowsUnknown
}

// OpenRows reports tables where the list of cases itself was unavailable.
// Provisional declarations need not have a lowered test at all.
func (c Code) OpenRows(add func(string, []string)) {
	for _, t := range c.Registrations {
		if t.RowsUnknown {
			add(t.FullName(), t.Container())
		}
	}
}

// SettledSites reports which declarations in identical source have enough
// registration evidence to compare their cases, including newly added rows.
func (c Code) SettledSites(before Code) map[syntax.Span]bool {
	out := make(map[syntax.Span]bool)
	for _, t := range c.Registrations {
		site := t.Declaration.Span()
		if _, duplicate := out[site]; duplicate {
			out[site] = false
		} else {
			out[site] = before.Known && settled(t)
		}
	}
	for _, t := range before.Registrations {
		if !settled(t) {
			out[t.Declaration.Span()] = false
		}
	}
	return out
}

// LocalTableSizes counts rows in complete registrations at unique sites in identical
// source. Even an unmodified file can draw different rows from another file.
func (c Code) LocalTableSizes(path string) map[syntax.Span]int {
	counts := map[syntax.Span]int{}
	for _, reg := range c.Registrations {
		site := reg.Declaration.Span()
		_, repeated := counts[site]
		counts[site] = 0
		if repeated || !settled(reg) || reg.Declaration.Tree().Path() != path {
			continue
		}
		outside := func(n syntax.Node) bool { return !n.Valid() || n.Tree() != reg.Declaration.Tree() }
		if !slices.ContainsFunc(reg.Rows, func(row lifecycle.Row) bool {
			return outside(row.At) || slices.ContainsFunc(row.Cells, func(c lifecycle.Cell) bool { return outside(c.Value) })
		}) {
			counts[site] = len(reg.Rows)
		}
	}
	return counts
}

// LostFileMatch reports a drop in discovery alongside a known file exclusion.
// A simultaneous source edit could also have removed tests.
func (c Code) LostFileMatch(next Code) bool {
	return c.Convention && next.Excluded && next.Discovered < c.Discovered
}

// DiscoveryChangeReason reports whether discovery in this file lost resolved
// tests or gained unsettled declarations relative to an earlier revision,
// returning the reason of a newly opened declaration when present.
func (c Code) DiscoveryChangeReason(next Code) (string, bool) {
	if len(next.OpenSites) > 0 {
		for _, site := range slices.Sorted(maps.Keys(next.OpenSites)) {
			if _, existed := c.OpenSites[site]; !existed {
				return next.OpenSites[site], true
			}
		}
	}
	if next.Discovered < c.Discovered && !c.LostFileMatch(next) {
		return next.Why, true
	}
	return "", false
}

// Code classifies a file. Outside the selection, the build alone can establish
// test code without discovering declarations. Known stays false in that case.
//
// Unsettled declarations can coexist with resolved tests. Tests stays true
// so those tests are lowered while Known stays false to show the uncertainty.
func (r *Revision) Code(path string, selected bool) Code {
	t, ok := r.program.Tree(path)
	if !ok {
		r.mu.Lock()
		defer r.mu.Unlock()
		if err := r.failed[path]; err != nil {
			return Code{Why: err.Error()}
		}
		return Code{Why: "it was not read"}
	}
	if !selected && t.Surface().Rules.ImportPath.TestOnly(path) {
		return Code{Tests: true, Why: "test declarations outside the selection were not examined"}
	}
	tests, open, err := r.scan.Discover(t)
	if err != nil {
		return Code{Why: r.fail(path, err).Error()}
	}
	openWhy := ""
	var openSites map[string]string
	for _, u := range open {
		if !u.Settled() {
			at := u.At
			if !at.Valid() {
				at = u.Declaration
			}
			// What is open may be in another file, such as the base of a base class.
			place := fmt.Sprintf("line %d", at.Span().Line)
			if at.Tree() != t {
				place += " of " + display.Path(at.Tree().Path())
			}
			name, _, _ := strings.Cut(at.Tree().Source(at.Span()), "\n")
			why := fmt.Sprintf("%s: %.60s is not resolved", place, name)
			switch {
			case u.Missing.Outcome == resolve.External:
				why = fmt.Sprintf("%s: %.60s is from outside the project, and no table describes it", place, name)
			case u.Missing.Reason != "":
				why += ": " + u.Missing.Reason
			}
			if openWhy == "" {
				openWhy = why
			}
			decl := u.Declaration
			if !decl.Valid() {
				decl = at
			}
			if decl.Valid() {
				sp := decl.Span()
				site := fmt.Sprintf("%09d-%09d", sp.Start, sp.End)
				if openSites == nil {
					openSites = map[string]string{}
				}
				if _, dup := openSites[site]; !dup {
					openSites[site] = why
				}
			}
		}
	}
	discovered := 0
	for _, test := range tests {
		if !test.Provisional {
			discovered++
		}
	}
	is, known := r.scan.TestCode(t.Root())
	convention, excluded := r.scan.FileConvention(t)
	code := Code{Convention: convention, Excluded: excluded, Discovered: discovered, OpenSites: openSites, Why: openWhy}
	if !t.HasLoss() {
		code.Registrations = tests
	}
	// A possible helper file can have no candidate declarations. Discovery
	// is complete even though calls into it have uncertain production status.
	if known || discovered > 0 || !t.HasLoss() {
		code.Tests = is || discovered > 0
		code.Known = openWhy == ""
	} else if openWhy == "" {
		code.Why = "it could not be parsed in full"
	}
	return code
}

// Tests lowers the tests of a file. Code says when they could not be found, and
// a test that could not be read is there with an unknown. Failed has the cause.
// A storage refusal instead aborts the scan and returns no partial file.
func (r *Revision) Tests(path string, limit uint64) ([]*graph.Test, error) {
	t, ok := r.program.Tree(path)
	if !ok {
		return nil, nil
	}
	tests, _, err := r.lower.File(t, limit)
	if errors.Is(err, graph.ErrFileLimit) {
		return nil, err
	}
	if err != nil {
		r.fail(path, err)
	}
	return tests, nil
}
