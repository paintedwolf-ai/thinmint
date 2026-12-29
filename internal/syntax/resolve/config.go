package resolve

import (
	"bytes"
	"cmp"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Support reports whether a file that is not source can say what import paths
// mean. A caller reads these files and passes them to New.
func Support(name string) bool {
	base := path.Base(name)
	return base == "go.mod" || base == "Cargo.toml" || base == "package.json" || base == "pyproject.toml" || base == "setup.cfg" || compiles(base)
}

// compiles reports whether a file configures a compiler that maps paths.
func compiles(base string) bool {
	return (strings.HasPrefix(base, "tsconfig") || strings.HasPrefix(base, "jsconfig")) && path.Ext(base) == ".json"
}

// config is what one configuration of a compiler says of paths without a dot.
type config struct {
	cyclic   bool      // an inherited configuration depends on itself
	extends  []string  // the configurations that it starts from, the last one first
	base     string    // the directory where such paths are looked up as well
	hasPaths bool      // whether compilerOptions.paths was present
	mappings []mapping // the longest start first
	from     string    // where their targets start without a base
}

// mapping sends the import paths of one pattern to places in the tree. A star
// in the pattern stands for the same text in the targets.
type mapping struct {
	pattern string
	targets []string
}

// covers gives the text that stands for the star of the pattern.
func (m mapping) covers(text string) (star string, ok bool) {
	before, after, open := strings.Cut(m.pattern, "*")
	if !open {
		return "", text == m.pattern
	}
	if len(text) < len(before)+len(after) || !strings.HasPrefix(text, before) || !strings.HasSuffix(text, after) {
		return "", false
	}
	return text[len(before) : len(text)-len(after)], true
}

// packageName reads the name of a package that other packages of the same
// checkout can import, and the file that its directory stands for.
func (ps *paths) packageName(dir string, data []byte) {
	var says struct{ Name, Main string }
	if json.Unmarshal(data, &says) != nil {
		return
	}
	if says.Name != "" {
		ps.packages[says.Name] = append(ps.packages[says.Name], dir)
	}
	if main := path.Join(dir, says.Main); main != dir {
		ps.mains[dir] = main
	}
}

// configured reads a configuration.
func (ps *paths) configured(name string, data []byte) {
	var says struct {
		Extends         any
		CompilerOptions struct {
			BaseURL *string
			Paths   map[string][]string
		}
	}
	if json.Unmarshal(relaxed(data), &says) != nil {
		return
	}
	dir, c := path.Dir(name), config{}
	bases, _ := says.Extends.([]any)
	if one, ok := says.Extends.(string); ok {
		bases = []any{one}
	}
	for _, b := range slices.Backward(bases) {
		if text, _ := b.(string); dotted(text) {
			c.extends = append(c.extends, path.Join(dir, text))
		}
	}
	c.from = dir
	if url := says.CompilerOptions.BaseURL; url != nil {
		c.base = path.Join(dir, *url)
	}
	c.hasPaths = says.CompilerOptions.Paths != nil
	for pattern, targets := range says.CompilerOptions.Paths {
		c.mappings = append(c.mappings, mapping{pattern, targets})
	}
	// A pattern without a star goes first, and then the one with the longest start.
	slices.SortFunc(c.mappings, func(a, b mapping) int {
		x, _, starA := strings.Cut(a.pattern, "*")
		y, _, starB := strings.Cut(b.pattern, "*")
		if starA != starB {
			return map[bool]int{true: 1, false: -1}[starA]
		}
		return cmp.Or(len(y)-len(x), strings.Compare(a.pattern, b.pattern))
	})
	ps.configs[name] = c
}

// whole adds to a configuration what it takes from those that it extends.
func (ps *paths) whole(name string) config {
	c := ps.configs[name]
	if len(c.extends) == 0 {
		return c
	}
	extends := c.extends
	c.extends = nil
	// A second visit before completion closes a cycle. Keep only the
	// original paths so other files can still see conflicting mappings.
	c.cyclic = true
	ps.configs[name] = c
	for _, up := range extends {
		if _, ok := ps.configs[up]; !ok {
			up += ".json"
		}
		from := ps.whole(up)
		if from.cyclic {
			return ps.configs[name]
		}
		if c.base == "" {
			c.base = from.base
		}
		if !c.hasPaths && from.hasPaths {
			c.hasPaths, c.mappings, c.from = true, from.mappings, from.from
		}
	}
	c.cyclic = false
	ps.configs[name] = c
	return c
}

func dotted(text string) bool {
	return text == "." || text == ".." || strings.HasPrefix(text, "./") || strings.HasPrefix(text, "../")
}

// mapped finds the file that the nearest configuration above a file gives a path
// without a dot. If only another one says something of the path, nobody knows
// which of them the tool reads.
func (ps *paths) mapped(rule language.ImportPath, from, text string) found {
	if rule.By != language.Relative || dotted(text) || len(ps.configs) == 0 {
		return found{}
	}
	for dir := path.Dir(from); ; dir = path.Dir(dir) {
		for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
			if c, ok := ps.configs[path.Join(dir, name)]; ok {
				if c.cyclic {
					return found{reason: configured}
				}
				if got := c.find(ps, rule, text); !got.none() {
					return got
				}
				return ps.elsewhereMapped(rule, text)
			}
		}
		if dir == "." || dir == "/" {
			return ps.elsewhereMapped(rule, text)
		}
	}
}

func (ps *paths) elsewhereMapped(rule language.ImportPath, text string) found {
	for _, c := range ps.configs {
		if !c.find(ps, rule, text).none() {
			return found{reason: configured}
		}
	}
	return found{}
}

// find gives the first target that exists. A pattern that covers every path says
// nothing of one that it does not find.
func (c config) find(ps *paths, rule language.ImportPath, text string) found {
	for _, m := range c.mappings {
		star, ok := m.covers(text)
		if !ok {
			continue
		}
		installed := false
		for _, t := range m.targets {
			t = path.Join(cmp.Or(c.base, c.from), t)
			if got := ps.at(rule, strings.Replace(t, "*", star, 1)); got.reason == "" {
				return got
			}
			installed = installed || strings.Contains(t, "node_modules/")
		}
		if m.pattern != "*" && !installed {
			return found{reason: configured}
		}
		break
	}
	if c.base != "" {
		if got := ps.at(rule, path.Join(c.base, text)); got.reason == "" {
			return got
		}
	}
	return found{}
}

// relaxed blanks the comments and the last commas that a configuration may have
// and JSON does not.
func relaxed(data []byte) []byte {
	out := slices.Clone(data)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			out[i] = ' '
		}
	}
	comma := -1
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"':
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
			comma = -1
		case c == '/' && i+1 < len(out) && (out[i+1] == '/' || out[i+1] == '*'):
			stop, skip := "\n", 0
			if out[i+1] == '*' {
				stop, skip = "*/", 2
			}
			end := len(out)
			if at := bytes.Index(out[i+2:], []byte(stop)); at >= 0 {
				end = i + 2 + at + skip
			}
			blank(i, end)
			i = end - 1
		case c == ',':
			comma = i
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\r' && c != '\n':
			comma = -1
		}
	}
	return out
}

// packagesOf lists the directories of the packages in the tree that a path
// starts with the name of.
func (ps *paths) packagesOf(text string) []string {
	for name := text; name != "." && name != "/"; name = path.Dir(name) {
		if dirs := ps.packages[name]; len(dirs) > 0 {
			return dirs
		}
	}
	return nil
}
