package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestCode reports whether a place in the source belongs to the tests and not to
// what they test. Where the build of a language separates the two, that decides.
// Elsewhere it is the whole file, if a runner reads it by its name or if it
// registers a test, a hook or a provider.
//
// A helper in a file of its own is not recognized, even if only tests import it.
func (s *Scan) TestCode(n syntax.Node) (is, known bool) {
	if v, ok := s.code.Load(n); ok {
		return v == yes, v != unsettled
	}
	is, known = s.testCode(n)
	a := unsettled
	if known {
		a = settled(is)
	}
	s.code.Store(n, a)
	return is, known
}

func (s *Scan) testCode(n syntax.Node) (is, known bool) {
	t := n.Tree()
	rules := t.Surface().Rules
	if rules.ImportPath.TestOnly(t.Path()) || onlyInTests(n) {
		return true, true
	}
	f := s.file(t)
	switch {
	case f.err != nil:
		return false, false
	case f.named:
		return true, true
	}
	role := s.program.LibraryMember(n)
	module := role != resolve.NonModular
	if module {
		if slices.ContainsFunc(f.tests, func(x *Test) bool { return within(n, x.Declaration) }) ||
			slices.ContainsFunc(f.prepares, func(d syntax.Node) bool { return within(n, d) }) {
			return true, true
		}
		// Guarded registrations can have unguarded helpers in a test target.
		if role != resolve.DefiniteLibrary {
			return false, false
		}
	} else if len(f.tests) > 0 || len(f.prepares) > 0 {
		return true, true
	}
	open := slices.ContainsFunc(f.open, func(u Unclassified) bool {
		return u.Missing.Outcome == resolve.Unknown && !onlyInTests(u.Declaration)
	})
	// No registration settled the role of a possible runner helper.
	return false, !f.selected && !open && (module || !t.HasLoss())
}

func within(n, outer syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		if n == outer {
			return true
		}
	}
	return false
}

// onlyInTests reports whether a place is only built with the tests, as under
// cfg(test) of Rust.
func onlyInTests(n syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		branch := n.Parent()
		if n.Kind() != syntax.Arm || !branch.Valid() || branch.Attr(syntax.AttrDecided) != "build" {
			continue
		}
		if taken(branch, n, resolve.WithoutTests) == no && taken(branch, n, resolve.WithTests) != no {
			return true
		}
	}
	return false
}

// taken reports whether a build takes an arm of a branch.
func taken(branch, arm syntax.Node, build resolve.Build) answer {
	out := yes
	for _, a := range branch.All(syntax.PartArms) {
		takes := built(a.One(syntax.PartTest), build)
		if a != arm {
			takes = takes.not()
		}
		if takes == no {
			return no
		}
		if takes == unsettled {
			out = unsettled
		}
		if a == arm {
			break
		}
	}
	return out
}

func built(n syntax.Node, build resolve.Build) answer {
	if value, known := build.Holds(n); known {
		return settled(value)
	}
	return unsettled
}

// prepares lists the hooks and providers of a file.
func (e *engine) prepares(t *syntax.Tree) []syntax.Node {
	var out []syntax.Node
	for _, s := range e.scopes {
		if s.node.Tree() != t {
			continue
		}
		for _, d := range slices.Concat(s.hooks, s.providers) {
			if d.decl.Tree() == t && !slices.Contains(out, d.decl) {
				out = append(out, d.decl)
			}
		}
	}
	return out
}

// FileConvention separates configurable collection from other reasons to
// read a file. An uncertain pattern may leave a file neither selected nor excluded.
func (s *Scan) FileConvention(t *syntax.Tree) (selected, excluded bool) {
	f := s.file(t)
	return f.selected, f.excluded
}

// ExcludedByConvention checks runner settings even without a syntax tree.
// It says nothing about other ways the file could register tests.
func (s *Scan) ExcludedByConvention(path, surface string) bool {
	e := s.newReader(s.program)
	e.project = newProject(s, e.constantText)
	var f file
	e.classifyPath(path, surface, &f)
	return f.excluded
}

func (e *reader) classifyPath(path, surface string, f *file) {
	var configured, possible bool
	for _, p := range e.provisions(surface) {
		c := p.row.Convention
		if c == nil || c.Files == nil {
			continue
		}
		match, known := e.project.candidate(path, p)
		f.named = f.named || match && known
		if c.FileOption != "" {
			configured = true
			possible = possible || match || !known
			f.selected = f.selected || match
		}
	}
	f.excluded = configured && !possible
	for _, tbl := range e.Set.Tables() {
		if slices.Contains(tbl.Surfaces, surface) && tbl.Marks != nil && len(tbl.Marks.Files) > 0 && inFiles(path, tbl.Marks.Files) {
			f.named = true
			return
		}
	}
}
