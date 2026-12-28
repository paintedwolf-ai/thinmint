package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/pelletier/go-toml/v2"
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
		ps.installer(dir, data, true, "project", "build-system", "tool.poetry")
	case "setup.cfg":
		ps.installer(dir, data, false, "metadata", "options")
	case "Cargo.toml":
		if crate, pkg := crateName(data); crate != "" {
			ps.crates[crate] = append(ps.crates[crate], dir)
			if pkg.library != "" {
				pkg.library = path.Join(dir, pkg.library)
			}
			ps.cargo[dir] = pkg
		}
	}
}

// A file configuring tools alone does not identify a project root.
func (ps *paths) installer(dir string, data []byte, toml bool, sections ...string) {
	found := false
	var targets [][]string
	var excluded []bool
	if toml {
		targets = make([][]string, len(sections))
		excluded = make([]bool, len(sections))
		for i, sec := range sections {
			targets[i] = strings.Split(sec, ".")
		}
	}
	ok := syntax.ReadSettings(data, toml, func(s syntax.Setting) {
		if s.Heading == "" {
			return
		}
		if toml {
			if strings.HasPrefix(s.Heading, "[[") {
				for i, target := range targets {
					if len(s.Path) <= len(target) && slices.Equal(s.Path, target[:len(s.Path)]) {
						excluded[i] = true
					}
				}
				return
			}
			for i, target := range targets {
				if !excluded[i] && slices.Equal(s.Path, target) {
					found = true
					return
				}
			}
			return
		}
		if slices.Contains(sections, strings.TrimSpace(s.Heading[1:len(s.Heading)-1])) {
			found = true
		}
	})
	if ok && found {
		ps.packaging[dir] = true
	}
}

// Bound the complete document before decoding even unrelated tables.
const cargoBytes = 16 << 10

type cargoPackage struct {
	library       string
	modernLibrary bool
	modernTests   bool
}

// Only the caller's root can establish import rules. For integration tests
// require automatic targets, without a manual list that could set an edition.
func (ps *paths) modernImports(root string) bool {
	dir := path.Dir(root)
	if path.Base(root) == "main.rs" && path.Base(dir) != "tests" {
		dir = path.Dir(dir)
	}
	if path.Base(dir) == "tests" {
		return ps.cargo[path.Dir(dir)].modernTests
	}
	for dir = path.Dir(root); ; dir = path.Dir(dir) {
		if pkg, ok := ps.cargo[dir]; ok {
			return root == pkg.library && pkg.modernLibrary
		}
		if dir == "." || dir == "/" {
			return false
		}
	}
}

// crateName returns the import name and package-relative source of the library.
// An empty path keeps a known package distinct from an external dependency.
func crateName(data []byte) (string, cargoPackage) {
	var doc map[string]any
	if len(data) > cargoBytes || toml.Unmarshal(data, &doc) != nil {
		return "", cargoPackage{}
	}
	pkg, _ := doc["package"].(map[string]any)
	name, _ := pkg["name"].(string)
	if name == "" {
		return "", cargoPackage{}
	}
	name = strings.ReplaceAll(name, "-", "_")
	lib, explicit := doc["lib"].(map[string]any)
	if !explicit {
		if doc["lib"] != nil || !automaticLibrary(pkg) {
			return name, cargoPackage{}
		}
	} else if value, ok := lib["name"]; ok {
		alias, _ := value.(string)
		if alias == "" {
			return name, cargoPackage{}
		}
		name = alias
	}
	file := "src/lib.rs"
	if value, ok := lib["path"]; ok {
		raw, _ := value.(string)
		file = path.Clean(raw)
		if file == "." || file == ".." || strings.HasPrefix(file, "../") || path.IsAbs(file) || strings.ContainsAny(file, "\\\x00") {
			return name, cargoPackage{}
		}
	}
	target := cargoPackage{library: file}
	switch pkg["edition"] {
	case "2018", "2021", "2024":
		target.modernLibrary = lib["edition"] == nil && !targetEdition(doc)
		target.modernTests = target.modernLibrary && doc["test"] == nil && (pkg["autotests"] == nil || pkg["autotests"] == true)
	}
	return name, target
}

// A file can be compiled as more than one target. Do not infer the
// package edition for a shared path when any target can override it.
func targetEdition(doc map[string]any) bool {
	for _, kind := range []string{"bin", "example", "test", "bench"} {
		items, ok := doc[kind].([]any)
		if !ok && doc[kind] != nil {
			return true
		}
		for _, item := range items {
			target, ok := item.(map[string]any)
			if !ok || target["edition"] != nil {
				return true
			}
		}
	}
	return false
}

// Cargo infers src/lib.rs independently of other targets in every edition.
// Check the shape of the edition without reading a parent workspace.
func automaticLibrary(pkg map[string]any) bool {
	if v, ok := pkg["autolib"]; ok && v != true {
		return false
	}
	switch edition := pkg["edition"].(type) {
	case nil:
		return true
	case string:
		return edition == "2015" || edition == "2018" || edition == "2021" || edition == "2024"
	case map[string]any:
		return len(edition) == 1 && edition["workspace"] == true
	}
	return false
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
