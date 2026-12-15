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
	if u.handle() != "" {
		if recv, method, ok := strings.Cut(name, "."); ok {
			if recv == u.handle() && !u.rebound {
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
// Production calls also require compiler confirmation of the qualifier.
func (f *frame) importedTarget(alias, symbol string, compiler bool) *unit {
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
	if candidate == nil || candidate.broken || TestFile(candidate.Path) {
		return nil
	}
	if candidate.helper {
		if candidate.unknown || f.p.files[candidate.Path].imports["testing"] != "testing" {
			return nil
		}
	} else if !compiler {
		return nil
	}
	if !slices.Contains(f.test.Dependencies, manifest) {
		f.test.Dependencies = append(f.test.Dependencies, manifest)
	}
	return candidate
}

// Package variables may be populated during initialization or by other
// tests. Their iteration bounds cannot be derived from the local body.
func (s source) goGlobals(root *node) []string {
	var scope string
	var names []string
	for _, n := range children(root) {
		if kind(n) == "package_clause" {
			scope = path.Dir(s.path) + ":" + s.text(n)
			continue
		}
		if kind(n) != "var_declaration" && kind(n) != "const_declaration" {
			continue
		}
		traverse(n, func(d *node) bool {
			if kind(d) != "var_spec" && kind(d) != "const_spec" {
				return true
			}
			for i := uint(0); i < d.ChildCount(); i++ {
				if d.FieldNameForChild(uint32(i)) == "name" {
					names = append(names, scope+"\x00"+s.text(d.Child(i)))
				}
			}
			return false
		})
	}
	return names
}
