package engine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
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

// Unanalyzed is a named path that may hold tests, none of which were read.
type Unanalyzed struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// UnsupportedFiles counts the selected files of a language that is not analyzed
// yet.
type UnsupportedFiles struct {
	Language string `json:"language"`
	Name     string `json:"name"`
	Files    int    `json:"files"`
	Reason   string `json:"reason"`
}

// NotSupported says for each language how many files were left out. With a base
// revision only changed files count.
func (r *Run) NotSupported() []string {
	changed := ""
	if r.Base != "" {
		changed = "changed "
	}
	var out []string
	for _, u := range r.Unsupported {
		files := "files were"
		if u.Files == 1 {
			files = "file was"
		}
		out = append(out, fmt.Sprintf("%d %s%s %s not analyzed: not supported yet, %s", u.Files, changed, u.Name, files, u.Reason))
	}
	return out
}

// nothingAnalyzed adds the whole request to the paths that were not analyzed, if
// only files of languages that are not supported yet could hold a test in it.
func (s *snapshot) nothingAnalyzed(run *Run, old *snapshot) {
	files := 0
	for _, u := range run.Unsupported {
		files += u.Files
	}
	if files == 0 || run.Tests > 0 || len(run.Errors) > 0 || len(run.UnanalyzedPaths) > 0 {
		return
	}
	for path, c := range s.code {
		if (c.Tests || !c.Known) && s.selected[path] && !s.unchanged(old, path) {
			return
		}
	}
	u := Unanalyzed{Path: ".", Reason: unsupportedReason(files)}
	run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
	run.Warnings = append(run.Warnings, u.String())
}

func (u Unanalyzed) String() string { return u.Path + ": not analyzed: " + u.Reason }

func sortedSet(items []string) []string {
	out := append([]string{}, items...)
	slices.Sort(out)
	return slices.Compact(out)
}

// recordSelection says what was asked for and which of it was not analyzed. A
// changed file that may hold tests counts as named, since the scan is about it.
func (s *snapshot) recordSelection(run *Run, o Options, old *snapshot) {
	run.Request = &Request{Paths: sortedSet(o.Paths), Severity: o.Severity, Rules: sortedSet(o.Rules), Explain: o.Explain, Direct: o.Direct}
	run.UnanalyzedPaths = append([]Unanalyzed{}, s.named.unanalyzed...)
	run.WithoutTests = s.named.empty
	addUnanalyzed := func(u Unanalyzed) {
		if !slices.ContainsFunc(run.UnanalyzedPaths, func(n Unanalyzed) bool { return n.Path == u.Path }) {
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
		}
	}
	for _, u := range language.Waiting() {
		var changed []string
		for path, file := range s.waiting {
			if w, _ := language.WaitingFor(path); w.Name == u.Name && file.selected && !s.unchanged(old, path) {
				changed = append(changed, path)
			}
		}
		if len(changed) > 0 {
			slices.Sort(changed)
			run.Unsupported = append(run.Unsupported, UnsupportedFiles{Language: u.Name, Name: u.DisplayName, Files: len(changed), Reason: u.Reason})
			if old != nil {
				reason := u.DisplayName + " is not supported yet: " + u.Reason
				for _, path := range changed {
					addUnanalyzed(Unanalyzed{Path: path, Reason: reason})
				}
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(s.unparsed)) {
		if s.selected[path] && !s.unchanged(old, path) {
			addUnanalyzed(Unanalyzed{Path: path, Reason: s.unparsed[path]})
		}
	}
	for _, u := range s.mayHoldTests(old) {
		switch {
		case slices.ContainsFunc(run.UnanalyzedPaths, func(n Unanalyzed) bool { return n.Path == u.Path }):
		case old != nil || s.named.coverage[u.Path] != nil:
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
		default:
			run.PossibleTests = append(run.PossibleTests, u)
		}
	}
	run.Warnings = append(run.Warnings, run.NotSupported()...)
	for _, u := range run.UnanalyzedPaths {
		run.Warnings = append(run.Warnings, u.String())
	}
	if n := len(run.PossibleTests); n > 0 {
		var first []string
		for _, u := range run.PossibleTests[:min(n, 3)] {
			first = append(first, u.Path+" ("+u.Reason+")")
		}
		run.Warnings = append(run.Warnings, fmt.Sprintf("%d files may hold tests that were not recognized: %s", n, strings.Join(first, "; ")))
	}
}

// selection matches tracked files against the named paths and counts what each
// name contributed, so one productive path cannot hide an empty one.
type selection struct {
	set      *frameworks.Set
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
	unsupported    int // files of languages that are not analyzed yet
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
func (u Unanalyzed) ScannerError() string { return u.Path + ": scanner error: " + u.Reason }

func unsupportedReason(files int) string {
	return fmt.Sprintf("it holds no test that was analyzed, and %d files of languages that are not supported yet", files)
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
			s.empty = append(s.empty, name)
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
	if s.otherFile(root, name) {
		return "", nil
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
	if u, waits := language.WaitingFor(name); waits && !directory {
		return u.DisplayName + " is not supported yet: " + u.Reason, nil
	}
	switch {
	case c.tracked == 0 && directory:
		return "no file in it is tracked by Git", nil
	case c.tracked == 0:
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
	if c.unsupported > 0 {
		return unsupportedReason(c.unsupported), nil
	}
	untracked, err := s.untrackedTests(root, name)
	if err != nil || untracked == "" {
		return "", err
	}
	return untracked + " may hold tests and is not tracked by Git", nil
}

// otherFile reports a file that holds no source, or whose content is not test
// code. Its state cannot hide a test.
func (s *selection) otherFile(root checkout, name string) bool {
	if _, waits := language.WaitingFor(name); waits {
		return false
	}
	info, err := os.Lstat(root.file(name))
	switch {
	case err != nil:
		return strings.HasPrefix(s.modes[name], "100") && !s.mayHoldTests(root, name)
	case info.Mode()&os.ModeSymlink != 0:
		target, err := filepath.EvalSymlinks(root.file(name))
		if err != nil {
			return false
		}
		info, err = os.Stat(target)
		return err == nil && info.Mode().IsRegular() && !input(filepath.ToSlash(target), s.set)
	}
	return info.Mode().IsRegular() && (excluded(name) || s.coverage[name].tracked == 0) && !s.mayHoldTests(root, name) || !info.IsDir() && !input(name, s.set)
}

// mayHoldTests reads one file on its own. A file that is gone from the work tree
// is read from the index.
func (s *selection) mayHoldTests(root checkout, name string) bool {
	if _, source := language.ForPath(name); !source {
		return false
	}
	data, err := root.workingFile(name)
	if errors.Is(err, errMissing) && s.oids[name] != "" {
		data, err = blob(s.oids[name])
	}
	if err != nil {
		return true
	}
	x := index.New(map[string]bool{name: true}, nil)
	if x.Add(name, data) != nil {
		return true
	}
	code := x.Open().Code(name)
	return code.Tests || !code.Known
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
	for _, file := range strings.Split(list, "\x00") {
		if file != "" && !excluded(file) && s.mayHoldTests(root, file) {
			return file, nil
		}
	}
	return "", nil
}
