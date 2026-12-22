package engine

import (
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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

// Unanalyzed is a named path from which no test file could be analyzed.
type Unanalyzed struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func (u Unanalyzed) String() string { return u.Path + ": not analyzed: " + u.Reason }

func sortedSet(items []string) []string {
	out := append([]string{}, items...)
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *snapshot) recordSelection(run *Run, o Options) {
	run.Request = &Request{Paths: sortedSet(o.Paths), Severity: o.Severity, Rules: sortedSet(o.Rules), Explain: o.Explain, Direct: o.Direct}
	run.UnanalyzedPaths = append([]Unanalyzed{}, s.unanalyzed...)
	for _, u := range s.unanalyzed {
		run.Warnings = append(run.Warnings, u.String())
	}
}

// selection matches tracked files against the named paths and counts what each
// name contributed, so one productive path cannot hide an empty one.
type selection struct {
	names    []string
	coverage map[string]*coverage
	// opaque holds nonregular index entries such as links and submodules.
	opaque map[string]string
}

type coverage struct {
	tracked, tests, read int
	failure              string
}

func newSelection(names []string) *selection {
	s := &selection{coverage: map[string]*coverage{}, opaque: map[string]string{}}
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

func (s *selection) track(file, mode string) {
	if !strings.HasPrefix(mode, "100") {
		s.opaque[file] = mode
	}
	s.covering(file, func(c *coverage) { c.tracked++ })
}

// read records the outcome for a supported file. An empty warning means that
// its contents were read.
func (s *selection) read(file, warning string) {
	if !graph.TestFile(file) {
		return
	}
	s.covering(file, func(c *coverage) {
		c.tests++
		if warning == "" {
			c.read++
		} else if c.failure == "" {
			c.failure = warning
		}
	})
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

func (s *selection) unanalyzed(root checkout) ([]Unanalyzed, error) {
	var out []Unanalyzed
	for _, name := range s.names {
		reason, err := s.reason(root, name)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			out = append(out, Unanalyzed{Path: name, Reason: reason})
		}
	}
	return out, nil
}

// reason explains why a name produced no analysis. It is empty when a test
// file was read and for a tracked directory that contains no test files.
func (s *selection) reason(root checkout, name string) (string, error) {
	c := s.coverage[name]
	if c.read > 0 {
		return "", nil
	}
	if excluded(name) {
		return "in an excluded directory", nil
	}
	if isSymlink(root.file(name)) {
		return "symbolic link", nil
	}
	for p := name; p != "."; p = path.Dir(p) {
		if s.opaque[p] == "160000" {
			return "in a submodule", nil
		}
	}
	info, statErr := os.Lstat(root.file(name))
	directory := statErr == nil && info.IsDir()
	switch {
	case c.tracked == 0 && directory:
		return "no file in it is tracked by Git", nil
	case c.tracked == 0:
		return "not tracked by Git", nil
	case c.tests > 0 && directory:
		return fmt.Sprintf("none of its %d test files could be read", c.tests), nil
	case statErr != nil:
		return "missing from the work tree", nil
	case c.tests > 0:
		return strings.TrimPrefix(c.failure, name+": "), nil
	case !directory && graph.Language(name) == "":
		return "unsupported file type", nil
	case !directory:
		return "not recognized as a test file", nil
	}
	untracked, err := untrackedTests(name)
	if err != nil || untracked == 0 {
		return "", err
	}
	return fmt.Sprintf("its only test files (%d) are not tracked by Git", untracked), nil
}

// untrackedTests counts test files under a directory that Git neither tracks
// nor ignores.
func untrackedTests(dir string) (int, error) {
	pathspec := ":/"
	if dir != "." {
		pathspec = ":(top,literal)" + dir
	}
	list, err := git("ls-files", "--others", "--exclude-standard", "--full-name", "-z", "--", pathspec)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, file := range strings.Split(list, "\x00") {
		if graph.TestFile(file) && !excluded(file) {
			n++
		}
	}
	return n, nil
}
