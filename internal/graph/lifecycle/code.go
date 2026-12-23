package lifecycle

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestCode reports whether a place in the source belongs to the tests and not to
// what they test. Where the build of a language separates the two, that decides.
// Elsewhere it is the whole file, if a runner reads it by its name or if it
// registers a test, a hook or a provider. That another file is what they test can
// be an assumption, since a helper in a file of its own looks the same.
func (s *Scan) TestCode(n syntax.Node) (is, known bool, assumed []resolve.Assumption) {
	is, known = s.registers(n)
	if known && !is {
		assumed = s.supposed(n.Tree())
	}
	return is, known, assumed
}

// registers reports whether the source of a file itself makes a place in it a part
// of the tests.
func (s *Scan) registers(n syntax.Node) (is, known bool) {
	t := n.Tree()
	rules := t.Surface().Rules
	if slices.ContainsFunc(rules.ImportPath.Tests, func(end string) bool { return strings.HasSuffix(t.Path(), end) }) || onlyInTests(n) || s.loadedByRunner(t) {
		return true, true
	}
	f := s.file(t)
	switch {
	case f.err != nil:
		return false, false
	case f.named:
		return true, true
	}
	var found []syntax.Node
	for _, x := range f.tests {
		found = append(found, x.Declaration)
	}
	found = slices.DeleteFunc(append(found, f.prepares...), onlyInTests)
	inTests := false
	for _, holds := range rules.BuildNames {
		inTests = inTests || holds
	}
	if inTests && len(found) > 0 {
		// The build also has files that are all tests, which the file itself does not say.
		is = slices.ContainsFunc(found, func(d syntax.Node) bool { return within(n, d) })
		return is, is
	}
	if len(found) > 0 {
		return true, true
	}
	open := slices.ContainsFunc(f.open, func(u Unclassified) bool {
		return u.Missing.Outcome == resolve.Unknown && !onlyInTests(u.Declaration)
	})
	return false, !open && len(t.Losses()) == 0
}

// loadedByRunner reports whether a runner loads a file as its own code.
func (s *Scan) loadedByRunner(t *syntax.Tree) bool {
	return slices.ContainsFunc(s.set.Tables(), func(f *frameworks.Table) bool {
		return f.Marks != nil && slices.Contains(f.Surfaces, t.Surface().Name) && slices.Contains(f.Marks.Files, path.Base(t.Path()))
	})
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
		if taken(branch, n, false) == no && taken(branch, n, true) != no {
			return true
		}
	}
	return false
}

// taken reports whether a build takes an arm of a branch.
func taken(branch, arm syntax.Node, tests bool) answer {
	out := yes
	for _, a := range branch.All(syntax.PartArms) {
		takes := yes
		if test := a.One(syntax.PartTest); test.Valid() {
			takes = built(test, tests)
		}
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

// built evaluates a build condition for a build with or without the tests. The
// names that the rules say hold are those that a build of the tests sets.
func built(n syntax.Node, tests bool) answer {
	switch n.Kind() {
	case syntax.Name:
		if holds, known := n.Tree().Surface().Rules.BuildNames[n.Name()]; known {
			return settled(holds && tests)
		}
	case syntax.OperatorNode:
		return combined(n, func(o syntax.Node) answer { return built(o, tests) })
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

// namedForTests reports whether a runner reads a file because of its name.
func (e *reader) namedForTests(t *syntax.Tree) bool {
	return slices.ContainsFunc(e.provisions(t.Surface().Name), func(p provision) bool {
		return p.row.Convention != nil && p.row.Convention.Files != nil && inFiles(t.Path(), p.row.Convention.Files)
	})
}

// Setting is an option in a configuration file that changes which declarations
// are tests. The scan does not follow it, so tests can be missing.
type Setting struct{ Path, Name string }

// Settings lists the options of that kind that the project sets.
func (s *Scan) Settings() []Setting {
	var out []Setting
	for _, t := range s.set.Tables() {
		for _, rows := range t.Lifecycle {
			for _, r := range rows {
				if r.Convention == nil {
					continue
				}
				for _, option := range r.Convention.Configured {
					out = append(out, s.sets(option, s.set.Settings(t.Framework))...)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Setting) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Name, b.Name))
	})
	return slices.Compact(out)
}

func (s *Scan) sets(option string, files []frameworks.SettingsFile) []Setting {
	var out []Setting
	line := regexp.MustCompile(`(?m)^[ \t]*["']?` + regexp.QuoteMeta(option) + `["']?[ \t]*[=:]`)
	for name, data := range s.support {
		if slices.ContainsFunc(files, func(f frameworks.SettingsFile) bool { return f.File == path.Base(name) }) && line.Match(data) {
			out = append(out, Setting{name, option})
		}
	}
	return out
}
