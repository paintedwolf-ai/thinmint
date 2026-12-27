package engine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Request records what a scan was asked to report, after defaults. Paths are
// repository-relative. An empty list selects the whole repository.
type Request struct {
	Paths    []string `json:"paths"`
	Severity string   `json:"severity"`
	Rules    []string `json:"rules"`
	Explain  string   `json:"explain"`
	Direct   bool     `json:"direct"`
}

// SelectionNotices distinguish known exclusions from failures to read a path.
type SelectionNotices struct {
	WithoutTests []string // named paths known to hold no tests
	Exclusion    string   // fewer tests found after runner selection changed
}

// Unanalyzed is a named path that may hold tests, none of which were read.
type Unanalyzed struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// DisplayPath keeps ordinary paths readable. If Go must escape any byte, retain the
// quotes too, so a literal escape sequence cannot resemble a control.
func DisplayPath(path string) string {
	quoted := strconv.Quote(path)
	if quoted[1:len(quoted)-1] == path {
		return path
	}
	return quoted
}

func (u Unanalyzed) String() string {
	return DisplayPath(u.Path) + ": not analyzed: " + u.Reason
}

func sortedSet(items []string) []string {
	out := append([]string{}, items...)
	slices.Sort(out)
	return slices.Compact(out)
}

// recordSelection says what was asked for and which of it was not analyzed. A
// changed file that may hold tests counts as named, since the scan is about it.
func (s *snapshot) recordSelection(run *Run, o Options, old *snapshot) error {
	run.Request = &Request{Paths: sortedSet(o.Paths), Severity: o.Severity, Rules: sortedSet(o.Rules), Explain: o.Explain, Direct: o.Direct}
	run.UnanalyzedPaths = append([]Unanalyzed{}, s.named.unanalyzed...)
	run.SelectionNotices.WithoutTests = s.named.empty
	seen := make(map[string]bool, len(run.UnanalyzedPaths))
	for _, u := range run.UnanalyzedPaths {
		seen[u.Path] = true
	}
	addUnanalyzed := func(u Unanalyzed) {
		if !seen[u.Path] {
			seen[u.Path] = true
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(s.unparsed)) {
		if !s.unchanged(old, path) {
			addUnanalyzed(Unanalyzed{Path: path, Reason: s.unparsed[path]})
		}
	}
	// A loss of discovery affects coverage even for a direct-only scan.
	// A concurrent source edit can also change the number of tests.
	if old != nil {
		var excluded []string
		for path := range s.selected {
			before, after := old.code[path], s.code[path]
			if before.LostFileMatch(after) {
				excluded = append(excluded, path)
			}
		}
		if n := len(excluded); n > 0 {
			slices.Sort(excluded)
			run.SelectionNotices.Exclusion = fmt.Sprintf("files with fewer tests discovered and no longer matched by runner file settings: %d (%s)", n, strings.Join(excluded[:min(n, 3)], ", "))
			run.Warnings = append(run.Warnings, run.SelectionNotices.Exclusion)
		}
	}
	possible, err := s.mayHoldTests(old)
	if err != nil {
		return err
	}
	for _, u := range possible {
		switch {
		case seen[u.Path]:
		case old != nil || s.named.coverage[u.Path] != nil:
			addUnanalyzed(u)
		default:
			run.PossibleTests = append(run.PossibleTests, u)
		}
	}
	for _, u := range run.UnanalyzedPaths {
		run.Warnings = append(run.Warnings, u.String())
	}
	if n := len(run.PossibleTests); n > 0 {
		var first []string
		for _, u := range run.PossibleTests[:min(n, 3)] {
			first = append(first, DisplayPath(u.Path)+" ("+u.Reason+")")
		}
		run.Warnings = append(run.Warnings, fmt.Sprintf("%d files may hold tests that were not recognized: %s", n, strings.Join(first, "; ")))
	}
	return nil
}

// selection matches tracked files against the named paths and counts what each
// name contributed, so one productive path cannot hide an empty one.
type selection struct {
	storage  *syntax.Storage
	set      *frameworks.Set
	implicit bool // repo root "." added implicitly when no paths were named
	names    []string
	coverage map[string]*coverage
	// modes holds the index mode of named files and of nonregular entries.
	modes map[string]string
	oids  map[string]string // of the named files in the index
	// unanalyzed names may hold tests that were not read. Empty names are
	// known to hold none.
	unanalyzed []Unanalyzed
	empty      []string
}

type coverage struct {
	tracked, tests int
	source         bool
	read           []string
	failure        string
}

func newSelection(names []string) *selection {
	s := &selection{coverage: map[string]*coverage{}, modes: map[string]string{}, oids: map[string]string{}}
	for _, name := range names {
		name = path.Clean(name)
		if s.coverage[name] == nil {
			s.names = append(s.names, name)
			s.coverage[name] = &coverage{}
		}
	}
	return s
}

// covering visits every name that is file or one of its parent directories.
func (s *selection) covering(file string, visit func(*coverage)) bool {
	found := false
	for p := file; ; p = path.Dir(p) {
		if c := s.coverage[p]; c != nil {
			visit(c)
			found = true
		}
		if p == "." {
			return found
		}
	}
}

func (s *selection) track(file, mode, oid string) {
	if s.coverage[file] != nil {
		s.oids[file] = oid
	}
	if s.coverage[file] != nil || !strings.HasPrefix(mode, "100") {
		s.modes[file] = mode
	}
	s.covering(file, func(c *coverage) { c.tracked++ })
}

// A diff can remove the last source in a directory. Most requests already
// have source in every target and need no second pass over the base files.
func (s *selection) includeDeleted(current, base map[string]string) {
	if !slices.ContainsFunc(s.names, func(name string) bool { return !s.coverage[name].source }) {
		return
	}
	for file := range base {
		if _, present := current[file]; present {
			continue
		}
		if _, source := language.ForPath(file); source {
			s.covering(file, func(c *coverage) { c.source = true })
		}
	}
}

// read records the outcome for one file. It is analyzed if its contents were read
// and are known to be test code.
func (s *selection) read(file string, code index.Code, read bool) {
	if code.Known && !code.Tests {
		return
	}
	s.covering(file, func(c *coverage) {
		c.tests++
		if code.Tests && read {
			c.read = append(c.read, file)
		} else if c.failure == "" {
			c.failure = code.Why
			if read {
				c.failure = "may hold tests, " + code.Why
			}
		}
	})
}

const inBase = "in the base revision: "

// recordErrors lists the files in which thinmint itself failed. Such a failure is
// a defect in thinmint and says nothing about the tests.
func (r *Run) recordErrors(current, old *snapshot) {
	add := func(s *snapshot, revision string) {
		if s == nil || s.failed == nil {
			return
		}
		failed := s.failed()
		for _, path := range slices.Sorted(maps.Keys(failed)) {
			r.Errors = append(r.Errors, Unanalyzed{Path: path, Reason: revision + failed[path].Error()})
		}
	}
	add(current, "")
	add(old, inBase)
	for _, e := range r.Errors {
		r.Warnings = append(r.Warnings, e.ScannerError())
	}
}

// ScannerError words the entry as a failure of thinmint.
func (u Unanalyzed) ScannerError() string {
	return DisplayPath(u.Path) + ": scanner error: " + u.Reason
}

// missing reports a name that neither the index nor the work tree knows.
func (s *selection) missing(root checkout) error {
	for _, name := range s.names {
		if s.coverage[name].tracked > 0 {
			continue
		}
		if _, err := os.Lstat(root.file(name)); err != nil {
			return fmt.Errorf("path %q not found", name)
		}
	}
	return nil
}

// settle classifies every name. A readable test file is analyzed unless
// parsed reports that syntax errors reach all of its tests.
func (s *selection) settle(root checkout, parsed func(string) bool) error {
	for _, name := range s.names {
		c := s.coverage[name]
		if slices.ContainsFunc(c.read, parsed) {
			continue
		}
		reason, err := s.reason(root, name)
		if err != nil {
			return err
		}
		if reason == "" {
			if !s.implicit {
				s.empty = append(s.empty, name)
			}
		} else {
			s.unanalyzed = append(s.unanalyzed, Unanalyzed{Path: name, Reason: reason})
		}
	}
	return nil
}

// reason explains why tests under a name may have been missed. It is empty
// for a file that is not a test file and for a tracked directory without any.
func (s *selection) reason(root checkout, name string) (string, error) {
	c := s.coverage[name]
	if other, err := s.otherFile(root, name); other || err != nil {
		return "", err
	}
	if excluded(name) {
		return "in an excluded directory", nil
	}
	info, statErr := os.Lstat(root.file(name))
	if statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "symbolic link", nil
	}
	for p := name; p != "."; p = path.Dir(p) {
		if s.modes[p] == "160000" {
			return "in a submodule", nil
		}
	}
	directory := statErr == nil && info.IsDir()
	switch {
	case c.tracked == 0 && directory && !c.source:
		return "no file in it is tracked by Git", nil
	case c.tracked == 0 && !directory:
		return "not tracked by Git", nil
	case statErr != nil:
		return "missing from the work tree", nil
	case len(c.read) > 0:
		return "syntax errors reach every test", nil
	case c.tests > 0 && directory:
		return fmt.Sprintf("none of its %d test files could be read, the first: %s", c.tests, c.failure), nil
	case c.tests > 0:
		return c.failure, nil
	}
	if !directory && !index.Reads(name, s.set) {
		return "not a supported input", nil
	}
	untracked, err := s.untrackedTests(root, name)
	if err != nil {
		return "", err
	}
	if untracked != "" {
		return untracked + " may hold tests and is not tracked by Git", nil
	}
	if directory && !c.source {
		return "no supported source in the selection", nil
	}
	return "", nil
}

// A known production file can be named even if excluded or missing.
func (s *selection) otherFile(root checkout, name string) (bool, error) {
	if !index.Reads(name, s.set) {
		return false, nil
	}
	info, err := os.Lstat(root.file(name))
	if err != nil && !strings.HasPrefix(s.modes[name], "100") ||
		err == nil && (!info.Mode().IsRegular() || !excluded(name) && s.coverage[name].tracked != 0) {
		return false, nil
	}
	possible, err := s.mayHoldTestsInBlob(root, name, s.oids[name])
	return !possible, err
}

// Queries without a report cannot return partial answers alongside scanner
// errors. Surface the first failure in the same path order as recordErrors.
func scannerFailure(failed map[string]error) error {
	if len(failed) == 0 {
		return nil
	}
	path := slices.Min(slices.Collect(maps.Keys(failed)))
	return fmt.Errorf("scanner error: %w", failed[path])
}

// A missing working file can still be read from the index. Ordinary read
// errors leave tests possible. A resource refusal stops the scan.
func (s *selection) mayHoldTestsInBlob(root checkout, name, oid string) (bool, error) {
	if _, source := language.ForPath(name); !source {
		return false, nil
	}
	data, err := root.workingFile(name)
	if errors.Is(err, errMissing) && oid != "" {
		data, err = blob(oid)
	}
	if err != nil {
		return true, nil
	}
	x := index.NewWithStorage(map[string]bool{name: true}, s.set, s.storage)
	if err := x.Add(name, data); err != nil {
		if syntax.Refused(err) {
			return false, err
		}
		return true, nil
	}
	open := x.Open()
	code := open.Code(name, true)
	if err := scannerFailure(open.Failed()); err != nil {
		return false, err
	}
	return code.Tests || !code.Known, nil
}

// untrackedTests returns the first file under a directory that may hold tests and
// that Git neither tracks nor ignores.
func (s *selection) untrackedTests(root checkout, dir string) (string, error) {
	pathspec := ":/"
	if dir != "." {
		pathspec = ":(top,literal)" + dir
	}
	list, err := git("ls-files", "--others", "--exclude-standard", "--full-name", "-z", "--", pathspec)
	if err != nil {
		return "", err
	}
	for file := range strings.SplitSeq(list, "\x00") {
		if file == "" || excluded(file) {
			continue
		}
		if possible, err := s.mayHoldTestsInBlob(root, file, s.oids[file]); err != nil {
			return "", err
		} else if possible {
			return file, nil
		}
	}
	return "", nil
}
