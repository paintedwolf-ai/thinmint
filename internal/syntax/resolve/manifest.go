package resolve

import (
	"path"
	"strings"
)

// manifest reads the names that a file which is not source gives to modules.
// Anything it does not recognize names nothing.
func (ps *paths) manifest(name string, data []byte) {
	dir := path.Dir(name)
	if compiles(path.Base(name)) {
		ps.mapped(dir, data)
		return
	}
	switch path.Base(name) {
	case "package.json":
		ps.packageName(dir, data)
	case "go.mod":
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "//")
			if words := strings.Fields(line); len(words) == 2 && words[0] == "module" {
				ps.roots = append(ps.roots, root{strings.Trim(words[1], "\"`"), dir})
				return
			}
		}
	case "Cargo.toml":
		if crate := crateName(string(data)); crate != "" {
			ps.crates[crate] = append(ps.crates[crate], dir)
		}
	}
}

// crateName is the name that other code uses for the library of a manifest.
func crateName(data string) string {
	section, crate := "", ""
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[] ")
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "name" {
			continue
		}
		value, _, _ = strings.Cut(value, "#")
		value = strings.ReplaceAll(strings.Trim(strings.TrimSpace(value), `"'`), "-", "_")
		if section == "lib" || section == "package" && crate == "" {
			crate = value
		}
	}
	return crate
}
