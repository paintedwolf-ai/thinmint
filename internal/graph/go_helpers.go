package graph

import (
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Read the leading module directive only. No module downloads, environment
// expansion, workspace lookups, or execution of the project toolchain.
func modulePath(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "//")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || fields[0] != "module" {
			return ""
		}
		name := fields[1]
		if v, err := strconv.Unquote(name); err == nil {
			name = v
		}
		if path.Clean(name) != name || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "/") {
			return ""
		}
		return name
	}
	return ""
}

func (s source) goImports(root *node) map[string]string {
	imports := map[string]string{}
	for _, stmt := range children(root) {
		if kind(stmt) != "import_declaration" {
			continue
		}
		traverse(stmt, func(n *node) bool {
			if kind(n) != "import_spec" {
				return true
			}
			name := s.text(field(n, "name"))
			target, err := strconv.Unquote(s.text(field(n, "path")))
			if err != nil {
				return false
			}
			if name == "" {
				name = path.Base(target)
			}
			if _, found := imports[name]; found {
				target = ""
			}
			imports[name] = target
			return false
		})
	}
	return imports
}

func (s source) testingHelper(n *node) bool {
	if s.lang != "go" || kind(n) != "function_declaration" || field(n, "result") != nil {
		return false
	}
	args := children(field(n, "parameters"))
	if len(args) == 0 || kind(field(args[0], "name")) != "identifier" {
		return false
	}
	typ := s.text(field(args[0], "type"))
	return typ == "*testing.T" || typ == "testing.TB"
}

// Keep the framework adapter independent of the helper's parameter spelling.
func (u *unit) testMethod(name string) string {
	if u.helper && len(u.params) > 0 {
		if recv, method, ok := strings.Cut(name, "."); ok {
			if recv == u.params[0] {
				return "t." + method
			}
			if recv == "t" {
				return ""
			}
		}
	}
	return name
}

func (p *program) manifest(dir string) string {
	for {
		file := path.Join(dir, "go.mod")
		if p.tracked[file] || p.files[file].modulePath != "" {
			return file
		}
		if dir == "." || path.Dir(dir) == dir {
			return ""
		}
		dir = path.Dir(dir)
	}
}

// Resolve an unshadowed package selector only inside the caller's module.
// Ordinary imported production calls and ambiguous definitions remain opaque.
func (f *frame) importedCheck(alias, symbol string) *unit {
	if !token.IsExported(symbol) || f.vars[alias] != nil || slices.Contains(f.u.params, alias) {
		return nil
	}
	m := f.p.files[f.u.Path]
	target := m.imports[alias]
	if target == "" || path.Clean(target) != target {
		return nil
	}
	manifest := f.p.manifest(path.Dir(f.u.Path))
	prefix := f.p.files[manifest].modulePath
	if prefix == "" || target != prefix && !strings.HasPrefix(target, prefix+"/") {
		return nil
	}
	dir := path.Join(path.Dir(manifest), strings.TrimPrefix(target, prefix))
	if f.p.manifest(dir) != manifest {
		return nil
	}
	key := dir + ":package " + path.Base(target) + "\x00" + symbol
	candidate := f.p.defs[key]
	if candidate == nil || !candidate.helper || candidate.unknown || candidate.broken || TestFile(candidate.Path) || f.p.files[candidate.Path].imports["testing"] != "testing" {
		return nil
	}
	if !slices.Contains(f.test.Dependencies, manifest) {
		f.test.Dependencies = append(f.test.Dependencies, manifest)
	}
	return candidate
}
