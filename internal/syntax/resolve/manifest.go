package resolve

import (
	"path"
	"slices"
	"strings"
)

// manifest reads the names that a file which is not source gives to modules.
// Anything it does not recognize names nothing.
func (ps *paths) manifest(name string, data []byte) {
	dir := path.Dir(name)
	if compiles(path.Base(name)) {
		ps.configured(name, data)
		return
	}
	switch path.Base(name) {
	case "package.json":
		ps.packageName(dir, data)
	case "go.mod":
		ps.roots = append(ps.roots, goModules(dir, string(data))...)
	case "pyproject.toml":
		ps.installer(dir, data, "project", "build-system", "tool.poetry")
	case "setup.cfg":
		ps.installer(dir, data, "metadata", "options")
	case "Cargo.toml":
		if crate, library := crateName(string(data)); crate != "" {
			ps.crates[crate] = append(ps.crates[crate], dir)
			ps.libraries[dir] = library
		}
	}
}

// installer notes that the packages in a directory are installed from there, if
// its manifest has one of the sections that say so. One that only configures
// tools says nothing of it.
func (ps *paths) installer(dir string, data []byte, sections ...string) {
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "[") && slices.Contains(sections, strings.Trim(line, "[] ")) {
			ps.installed[dir] = true
		}
	}
}

// crateName is the name that other code uses for the library of a manifest, and
// the file of the library.
func crateName(data string) (crate, library string) {
	section := ""
	library = "src/lib.rs"
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[] ")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value, _, _ = strings.Cut(value, "#")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key = strings.TrimSpace(key); {
		case key == "path" && section == "lib":
			library = path.Clean(value)
			continue
		case key != "name":
			continue
		}
		value = strings.ReplaceAll(value, "-", "_")
		if section == "lib" || section == "package" && crate == "" {
			crate = value
		}
	}
	return crate, library
}

// goModules reads the module of a go.mod and those it replaces.
func goModules(dir, data string) []root {
	var out []root
	required, block := map[string]string{}, ""
	replace := map[string][]string{}
	for _, line := range strings.Split(data, "\n") {
		line, _, _ = strings.Cut(line, "//")
		words := strings.Fields(line)
		switch {
		case len(words) == 0:
			continue
		case words[0] == ")":
			block = ""
			continue
		case len(words) == 2 && words[1] == "(":
			block = words[0]
			continue
		case block != "":
			words = append([]string{block}, words...)
		}
		for i := range words {
			words[i] = strings.Trim(words[i], "\"`")
		}
		switch {
		case words[0] == "module" && len(words) == 2:
			out = append(out, root{prefix: words[1], dir: dir})
		case words[0] == "require" && len(words) == 3:
			required[words[1]] = words[2]
		case words[0] == "replace" && len(words) > 3:
			replace[strings.Join(words[1:], " ")] = words[1:]
		}
	}
	for _, words := range replace {
		at := slices.Index(words, "=>")
		if at < 1 || at+1 >= len(words) || at == 2 && required[words[0]] != "" && required[words[0]] != words[1] {
			continue // or it replaces a version that is not used
		}
		r := root{prefix: words[0], replaces: true, within: dir}
		to := words[at+1]
		if to == r.prefix && at+2 < len(words) {
			continue // only the version changes
		}
		if to == "." || to == ".." || strings.HasPrefix(to, "./") || strings.HasPrefix(to, "../") {
			if to = path.Join(dir, to); to != ".." && !strings.HasPrefix(to, "../") {
				r.dir = to
			}
		}
		out = append(out, r)
	}
	return out
}
