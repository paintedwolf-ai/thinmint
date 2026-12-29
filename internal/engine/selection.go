package engine

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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

func sortedSet(items []string) []string {
	out := append([]string{}, items...)
	slices.Sort(out)
	return slices.Compact(out)
}

func stripPathPrefix(path, reason string) string {
	reason = strings.TrimPrefix(reason, path+": ")
	return strings.TrimPrefix(reason, display.Path(path)+": ")
}

const noReadableTests = "syntax errors left no readable tests"

type parseCoverage uint8

const (
	readable parseCoverage = iota
	newLoss
	existingLoss
)

// Loss can reach a declaration from another file. Without a declaration,
// only damage to the test file itself can establish missing coverage.
func (s *snapshot) lostTests(path string, tests []*graph.Test) bool {
	if len(tests) == 0 {
		c := s.code[path]
		return c.Tests && c.Discovered == 0 && s.index.Losses(path) != 0
	}
	return !slices.ContainsFunc(tests, func(t *graph.Test) bool { return !t.ParseLoss() })
}

// Identical revisions skip analysis. If there is syntax damage, establish
// just one readable owner per requested name, sharing work across overlaps.
func (s *snapshot) coverIdentical() ([]Unanalyzed, []Unanalyzed, error) {
	if s.parsing == nil {
		return nil, nil, nil
	}
	var refused, errs []Unanalyzed
	for _, name := range s.named.names {
		for _, file := range s.named.coverage[name].read {
			if _, seen := s.parsing[file]; !seen {
				tests, err := s.lower(file)
				if errors.Is(err, graph.ErrFileLimit) {
					s.parsing[file] = existingLoss
					refused = append(refused, Unanalyzed{Path: file, Reason: stripPathPrefix(file, err.Error())})
					errs = append(errs, fileRefusalError(file, "", err)...)
					continue
				}
				if err != nil {
					return nil, nil, err
				}
				s.parsing[file] = readable
				if s.lostTests(file, tests) {
					s.parsing[file] = existingLoss
				}
			}
			if s.parsing[file] == readable {
				break
			}
		}
	}
	return refused, errs, nil
}

// recordSelection says what was asked for and which of it was not analyzed. A
// changed file that may hold tests counts as named, since the scan is about it.
func (s *snapshot) recordSelection(run *Run, o Options, old *snapshot, moves fileMoves) error {
	parsed := func(file string) bool { return s.parsing[file] == readable }
	if err := s.named.settle(s.root, parsed); err != nil {
		return err
	}
	refused := run.UnanalyzedPaths
	run.Request = &Request{Paths: sortedSet(o.Paths), Severity: o.Severity, Rules: sortedSet(o.Rules), Explain: o.Explain, Direct: o.Direct}
	run.UnanalyzedPaths = append([]Unanalyzed{}, refused...)
	run.SelectionNotices.WithoutTests = s.named.empty
	seen := make(map[string]bool, len(run.UnanalyzedPaths)+len(s.named.unanalyzed))
	for _, u := range refused {
		seen[u.Path] = true
	}
	for _, u := range s.named.unanalyzed {
		if !seen[u.Path] {
			seen[u.Path] = true
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(s.parsing)) {
		if !seen[path] && s.parsing[path] == newLoss {
			seen[path] = true
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, Unanalyzed{Path: path, Reason: noReadableTests})
		}
	}
	// A missing named source can also be settled by proving from the
	// index that it is production code. Never extend this to directory members.
	for _, path := range s.named.empty {
		if s.unread[path] != "" {
			seen[path] = true
		}
	}
	// A loss of discovery affects coverage even for a direct-only scan.
	// A concurrent source edit can also change the number of tests.
	if old != nil {
		for _, path := range slices.Sorted(maps.Keys(s.selected)) {
			if seen[path] || !s.code[path].Tests {
				continue
			}
			from := moves.at(path).from
			if !old.bad[from] {
				continue
			}
			reason := old.unread[from]
			if reason == "" {
				continue
			}
			seen[path] = true
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, Unanalyzed{Path: path, Reason: inBase + stripPathPrefix(path, reason)})
		}
		var excluded []string
		for path := range s.selected {
			before, after := old.code[moves.at(path).from], s.code[path]
			if before.LostFileMatch(after) {
				excluded = append(excluded, path)
			}
		}
		if n := len(excluded); n > 0 {
			slices.Sort(excluded)
			excluded = excluded[:min(n, 3)]
			for i, path := range excluded {
				excluded[i] = display.Path(path)
			}
			run.SelectionNotices.Exclusion = fmt.Sprintf("files with fewer tests discovered and no longer matched by runner file settings: %d (%s)", n, strings.Join(excluded, ", "))
			run.Warnings = append(run.Warnings, run.SelectionNotices.Exclusion)
		}
	}
	possible, err := s.mayHoldTests(old, seen, moves)
	if err != nil {
		return err
	}
	for _, u := range possible {
		if old != nil || s.unread[u.Path] != "" || s.named.coverage[u.Path] != nil {
			run.UnanalyzedPaths = append(run.UnanalyzedPaths, u)
		} else {
			run.PossibleTests = append(run.PossibleTests, u)
		}
	}
	if n := len(run.PossibleTests); n > 0 {
		var first []string
		for _, u := range run.PossibleTests[:min(n, 3)] {
			first = append(first, display.Path(u.Path)+" ("+u.Reason+")")
		}
		run.Warnings = append(run.Warnings, fmt.Sprintf("%d files may hold tests that were not recognized: %s", n, strings.Join(first, "; ")))
	}
	slices.SortFunc(run.UnanalyzedPaths, func(a, b Unanalyzed) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Reason, b.Reason))
	})
	run.UnanalyzedPaths = slices.Compact(run.UnanalyzedPaths)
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
	modes         map[string]string
	oids          map[string]string // of the named files in the index
	settingOIDs   map[string]string // of tracked runner settings files in the index
	settingNonReg map[string]bool   // tracked runner settings files with nonregular mode
	settings      *runnerSettings
	idxSettings   *runnerSettings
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

func newSelection(names []string, set *frameworks.Set, storage *syntax.Storage) *selection {
	s := &selection{coverage: map[string]*coverage{}, modes: map[string]string{}, oids: map[string]string{}}
	s.set, s.storage = set, storage
	if len(names) == 0 {
		names = []string{"."}
		s.implicit = true
	}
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
	set := s.set
	if set == nil {
		set = frameworks.Builtin()
	}
	if !excluded(file) && set.Configures(file) {
		if s.settingOIDs == nil {
			s.settingOIDs = map[string]string{}
		}
		if !strings.HasPrefix(mode, "100") {
			if s.settingNonReg == nil {
				s.settingNonReg = map[string]bool{}
			}
			s.settingNonReg[file] = true
			s.settingOIDs[file] = ""
		} else {
			s.settingOIDs[file] = oid
		}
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
			c.failure = stripPathPrefix(file, code.Why)
			if read {
				c.failure = "may hold tests, " + c.failure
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
		return noReadableTests, nil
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
		return display.Path(untracked) + " may hold tests and is not tracked by Git", nil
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
	return fmt.Errorf("%s: scanner error: %w", display.Path(path), failed[path])
}

// runnerSettings indexes runner settings files by their containing directory.
// A nil byte slice marks a settings file that exists but could not be read.
type runnerSettings struct {
	byDir map[string]map[string][]byte
}

func (rs *runnerSettings) add(file string, data []byte) {
	if rs.byDir == nil {
		rs.byDir = map[string]map[string][]byte{}
	}
	dir := path.Dir(file)
	if rs.byDir[dir] == nil {
		rs.byDir[dir] = map[string][]byte{}
	}
	rs.byDir[dir][file] = data
}

// forFile returns the settings files in the directory of name and its ancestors.
func (rs runnerSettings) forFile(name string) map[string][]byte {
	if len(rs.byDir) == 0 {
		return nil
	}
	var out map[string][]byte
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		if m := rs.byDir[dir]; len(m) > 0 {
			if out == nil {
				out = make(map[string][]byte, len(m))
			}
			for sp, data := range m {
				out[sp] = data
			}
		}
		if dir == "." || dir == "/" {
			break
		}
	}
	return out
}

// workingSettings reads tracked runner settings from the working tree only.
// A missing or unreadable working-tree settings file is recorded as nil so
// lifecycle marks governed files unknown rather than judging working files with
// stale index settings.
func (s *selection) workingSettings(root checkout) runnerSettings {
	if s.settings != nil {
		return *s.settings
	}
	var rs runnerSettings
	for _, name := range slices.Sorted(maps.Keys(s.settingOIDs)) {
		if s.settingNonReg[name] {
			rs.add(name, nil)
			continue
		}
		data, err := root.workingFile(name)
		if err != nil {
			rs.add(name, nil)
			continue
		}
		if data == nil {
			data = []byte{}
		}
		rs.add(name, data)
	}
	s.settings = &rs
	return rs
}

// indexSettings reads tracked runner settings from the Git index. It is only
// used when classifying content that was itself read from the index.
func (s *selection) indexSettings(root checkout) runnerSettings {
	if s.idxSettings != nil {
		return *s.idxSettings
	}
	var rs runnerSettings
	for _, name := range slices.Sorted(maps.Keys(s.settingOIDs)) {
		oid := s.settingOIDs[name]
		if s.settingNonReg[name] || oid == "" {
			rs.add(name, nil)
			continue
		}
		data, err := blob(root.dir, oid)
		if err != nil {
			rs.add(name, nil)
			continue
		}
		if data == nil {
			data = []byte{}
		}
		rs.add(name, data)
	}
	s.idxSettings = &rs
	return rs
}

// classifyBlob parses a single source blob in isolation with the runner
// settings in its directory and ancestors. Unreadable settings files (nil
// content) are tracked without content so index.Open passes them as nil to
// lifecycle, which marks only governed files unsettled. Non-refusal Add errors
// on the source file yield an unknown classification; resource refusals and
// scanner failures return an error.
func classifyBlob(name string, data []byte, set *frameworks.Set, settings runnerSettings, storage *syntax.Storage) (index.Code, error) {
	if set == nil {
		set = frameworks.Builtin()
	}
	applicable := settings.forFile(name)
	tracked := make(map[string]bool, len(applicable)+1)
	tracked[name] = true
	for sp := range applicable {
		tracked[sp] = true
	}
	x := index.NewWithStorage(tracked, set, storage)
	for _, sp := range slices.Sorted(maps.Keys(applicable)) {
		if sp == name {
			continue
		}
		sdata := applicable[sp]
		if sdata == nil {
			continue
		}
		if err := x.Add(sp, sdata); err != nil {
			if syntax.Refused(err) {
				return index.Code{}, err
			}
			// Leave unreadable in support so index.Open records settings[sp] = nil.
			continue
		}
	}
	if err := x.Add(name, data); err != nil {
		if syntax.Refused(err) {
			return index.Code{}, err
		}
		return index.Code{}, nil
	}
	open := x.Open()
	code := open.Code(name, true)
	if err := scannerFailure(open.Failed()); err != nil {
		return index.Code{}, err
	}
	return code, nil
}

// A missing working file can still be read from the index. Ordinary read
// errors leave tests possible. A resource refusal or scanner failure stops the scan.
func (s *selection) mayHoldTestsInBlob(root checkout, name, oid string) (bool, error) {
	if _, source := language.ForPath(name); !source {
		return false, nil
	}
	data, err := root.workingFile(name)
	fromIndex := false
	if errors.Is(err, errMissing) && oid != "" {
		data, err = blob(root.dir, oid)
		fromIndex = true
	}
	if err != nil {
		return true, nil
	}
	settings := s.workingSettings(root)
	if fromIndex {
		settings = s.indexSettings(root)
	}
	code, err := classifyBlob(name, data, s.set, settings, s.storage)
	if err != nil {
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
	list, err := git("ls-files", root.dir, "--others", "--exclude-standard", "--full-name", "-z", "--", pathspec)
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
