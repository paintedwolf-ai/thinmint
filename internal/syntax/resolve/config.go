package resolve

import (
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Support reports whether a file that is not source can say what import paths
// mean. A caller reads these files and passes them to New and NewFiles.
func Support(name string) bool {
	base := path.Base(name)
	return base == "go.mod" || base == "Cargo.toml" || base == "package.json" || compiles(base)
}

// compiles reports whether a file configures a compiler that maps paths.
func compiles(base string) bool {
	return (strings.HasPrefix(base, "tsconfig") || strings.HasPrefix(base, "jsconfig")) && path.Ext(base) == ".json"
}

// mapping sends the import paths of one pattern to places in the tree. A star
// in the pattern stands for the same text in the targets.
type mapping struct {
	pattern string
	targets []string
}

// packageName reads the name of a package that other packages of the same
// checkout can import.
func (ps *paths) packageName(dir string, data []byte) {
	var says struct{ Name string }
	if json.Unmarshal(data, &says) == nil && says.Name != "" {
		ps.packages[says.Name] = append(ps.packages[says.Name], dir)
	}
}

func (ps *paths) mapped(dir string, data []byte) {
	var says struct {
		CompilerOptions struct {
			BaseURL string
			Paths   map[string][]string
		}
	}
	if json.Unmarshal(relaxed(data), &says) != nil {
		return
	}
	for pattern, targets := range says.CompilerOptions.Paths {
		m := mapping{pattern: pattern}
		for _, t := range targets {
			m.targets = append(m.targets, path.Join(dir, says.CompilerOptions.BaseURL, t))
		}
		ps.mappings = append(ps.mappings, m)
	}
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
			if at := strings.Index(string(out[i+2:]), stop); at >= 0 {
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

// aliased lists the files that a path without a dot could mean if some
// configuration maps it: by a pattern that the tree states, or, for a tool whose
// configuration is a program, any file whose path ends the same way.
func (ps *paths) aliased(rule language.ImportPath, text string) []string {
	var out []string
	take := func(got found) {
		if got.file != "" {
			out = append(out, got.file)
		}
		out = append(out, got.many...)
	}
	for _, m := range ps.mappings {
		before, after, open := strings.Cut(m.pattern, "*")
		if !open && text != m.pattern || len(text) < len(before)+len(after) || !strings.HasPrefix(text, before) || !strings.HasSuffix(text, after) {
			continue
		}
		for _, t := range m.targets {
			take(ps.at(rule, strings.Replace(t, "*", text[len(before):len(text)-len(after)], 1)))
		}
	}
	_, rest, _ := strings.Cut(text, "/")
	for _, end := range []string{text, rest} {
		if end = strings.Trim(path.Clean(end), "/"); end == "." || end == "" {
			continue
		}
		take(ps.below(rule, end))
		for suffix, others := range rule.Replaces {
			if stem, ok := strings.CutSuffix(end, suffix); ok {
				for _, other := range others {
					take(ps.below(rule, stem+other))
				}
			}
		}
	}
	return out
}
