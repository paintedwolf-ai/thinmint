package lifecycle

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// importers finds the files that could be a part of the tests although nothing in
// them says so.
type importers struct {
	*Scan
	trees   []*syntax.Tree
	named   map[string]*syntax.Tree
	tested  map[string]bool            // directories with tests
	loads   map[string][]string        // the files that a file imports
	loose   map[string]map[string]bool // the words in the imports of a file that lead to no certain file
	any     map[string]bool            // files that can import any other
	is      map[string]answer          // whether a file is test code
	reached map[string]answer          // whether tests import a file, directly or through others
	used    map[string]bool            // files that production certainly imports
}

// supposed lists what it relies on that a file which is no test code is what the
// tests are for.
func (s *Scan) supposed(t *syntax.Tree) []resolve.Assumption {
	at := s.sight(t)
	reason, found := at.helpers.get(func() map[string]resolve.Assumes { return s.helpers(at.trees) })[t.Path()]
	if !found {
		return nil
	}
	return []resolve.Assumption{{Reason: reason, Name: t.Path(), At: t.Root()}}
}

// helpers lists the files that tests import and production does not, and that lie
// where the tests are, with what it takes to call them production.
func (s *Scan) helpers(trees []*syntax.Tree) map[string]resolve.Assumes {
	c := &importers{s, trees, map[string]*syntax.Tree{}, map[string]bool{}, map[string][]string{}, map[string]map[string]bool{}, map[string]bool{}, map[string]answer{}, map[string]answer{}, map[string]bool{}}
	for _, t := range trees {
		c.read(t)
	}
	for _, t := range trees {
		if is := c.is[t.Path()]; is != no {
			c.reach(t, is)
		}
	}
	for _, t := range trees {
		if c.is[t.Path()] == no && (c.reached[t.Path()] == no || !c.besideTests(t)) {
			c.use(t)
		}
	}
	out := map[string]resolve.Assumes{}
	for _, t := range trees {
		name := t.Path()
		if c.is[name] != no || c.used[name] || c.reached[name] == no || !c.besideTests(t) {
			continue
		}
		out[name] = ImportedByTests
		if c.reached[name] == unsettled || slices.ContainsFunc(trees, func(by *syntax.Tree) bool { return by != t && c.is[by.Path()] != yes && c.may(by, t) }) {
			out[name] = ImportedByUnknown
		}
	}
	return out
}

func (c *importers) read(t *syntax.Tree) {
	name := t.Path()
	is, known := c.registers(t.Root())
	c.is[name], c.reached[name] = settled(is), no
	if !known {
		c.is[name] = unsettled
	}
	c.named[name] = t
	c.tested[path.Dir(name)] = c.tested[path.Dir(name)] || len(c.file(t).tests) > 0
	files, complete := c.program.Imports(name)
	c.loads[name] = files
	if !complete {
		c.any[name], c.loose[name] = len(t.Losses()) > 0, map[string]bool{}
		c.notPlaced(t, t.Root())
	}
}

// aPart is a part of a path as an import writes it.
var aPart = regexp.MustCompile("[^\\s\"'`./\\\\:;,()]+")

// notPlaced notes the words of the imports that lead to no certain file.
func (c *importers) notPlaced(t *syntax.Tree, n syntax.Node) {
	name := t.Path()
	switch n.Kind() {
	case syntax.Import:
		if id := c.program.Identity(n); id.Outcome != resolve.External || len(id.Assumed) > 0 {
			c.words(t, n)
		}
		return
	case syntax.Call:
		dynamic, callee := t.Surface().Rules.ImportPath.Dynamic, n.One(syntax.PartCallee)
		if len(dynamic) == 0 || !callee.Valid() {
			break
		}
		if id := c.program.Identity(callee); id.Outcome != resolve.External || !slices.Contains(dynamic, id.FullName()) {
			break
		}
		for _, a := range n.All(syntax.PartArguments) {
			if argumentValue(a).Kind() == syntax.Literal {
				c.words(t, a)
			} else {
				c.any[name] = true
			}
		}
	}
	for _, child := range n.Children() {
		c.notPlaced(t, child)
	}
}

func (c *importers) words(t *syntax.Tree, n syntax.Node) {
	for _, w := range aPart.FindAllString(t.Source(n.Span()), -1) {
		c.loose[t.Path()][w] = true
	}
}

// may reports whether a file has an import that is not placed and could name
// another.
func (c *importers) may(by, t *syntax.Tree) bool {
	return c.any[by.Path()] || c.loose[by.Path()][moduleName(t)]
}

// reach notes what a file imports that is test code or that tests import.
func (c *importers) reach(from *syntax.Tree, how answer) {
	for _, t := range c.mayLoad(from) {
		name, as := t.Path(), how
		if t == from || c.is[name] == yes {
			continue
		}
		if c.may(from, t) {
			as = unsettled
		}
		if was := c.reached[name]; was == yes || was == as {
			continue
		}
		c.reached[name] = as
		c.reach(t, as)
	}
}

// mayLoad lists the files that a file imports, or could import.
func (c *importers) mayLoad(from *syntax.Tree) []*syntax.Tree {
	var out []*syntax.Tree
	for _, name := range c.loads[from.Path()] {
		if t := c.named[name]; t != nil {
			out = append(out, t)
		}
	}
	if c.loose[from.Path()] == nil {
		return out
	}
	for _, t := range c.trees {
		if c.may(from, t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// use notes what production imports, directly or through others.
func (c *importers) use(t *syntax.Tree) {
	if c.used[t.Path()] {
		return
	}
	c.used[t.Path()] = true
	for _, name := range c.loads[t.Path()] {
		if to := c.named[name]; to != nil && c.is[name] == no && !c.may(t, to) {
			c.use(to)
		}
	}
}

// moduleName is the last part of what an import calls a file.
func moduleName(t *syntax.Tree) string {
	rules := t.Surface().Rules.ImportPath
	dir, name := path.Split(t.Path())
	if len(rules.Tests) > 0 || slices.Contains(rules.Suffixes, "/"+name) {
		return path.Base(dir)
	}
	name, _, _ = strings.Cut(name, ".")
	return name
}

// besideTests reports whether a file that only tests import can be a part of them.
// Where a build separates the tests, that is a package without tests of its own,
// or one that nothing outside the project can import. Elsewhere it is a file in a
// directory with tests, or below one.
func (c *importers) besideTests(t *syntax.Tree) bool {
	rules, dir := t.Surface().Rules.ImportPath, path.Dir(t.Path())
	if len(rules.Tests) > 0 {
		return !c.tested[dir] || slices.ContainsFunc(strings.Split(dir, "/"), func(part string) bool { return slices.Contains(rules.Private, part) })
	}
	for ; !c.tested[dir]; dir = path.Dir(dir) {
		if dir == path.Dir(dir) {
			return false
		}
	}
	return true
}
