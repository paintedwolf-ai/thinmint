package graph

import (
	"path/filepath"
	"slices"
	"strings"
)

// Only local exports are eligible for direct import binding. Re-exports and
// dynamic module loading require resolution beyond the declaring file.
func (s source) jsExports(root *node) map[string]string {
	out := map[string]string{}
	put := func(name, local string) {
		if _, exists := out[name]; exists {
			local = ""
		}
		out[name] = local
	}
	for _, stmt := range children(root) {
		if kind(stmt) != "export_statement" || field(stmt, "source") != nil {
			continue
		}
		def := stmt.ChildCount() > 1 && kind(stmt.Child(1)) == "default"
		for _, decl := range children(stmt) {
			switch kind(decl) {
			case "function_declaration", "class_declaration":
				name := s.text(field(decl, "name"))
				if def {
					put("default", name)
				} else {
					put(name, name)
				}
			case "lexical_declaration":
				for _, d := range children(decl) {
					name := s.text(field(d, "name"))
					put(name, name)
				}
			case "identifier":
				if def {
					put("default", s.text(decl))
				}
			case "export_clause":
				for _, d := range children(decl) {
					name := s.text(field(d, "name"))
					alias := s.text(field(d, "alias"))
					if alias == "" {
						alias = name
					}
					put(alias, name)
				}
			}
		}
	}
	return out
}

// Resolve simple receiver calls in a class and its single, file-local
// inheritance chain. Dynamic dispatch, descriptors and bases from other
// modules cannot be established by this relation.
type classScope struct{ owner, receiver string }

func (s source) pythonClasses(root *node, m *module) {
	byStart := map[int]*unit{}
	for i := range m.defs {
		u := &m.defs[i]
		byStart[u.Start] = u
	}
	m.classes = map[int]classScope{}
	m.bases = map[string]string{}
	m.truthHooks = map[string]bool{}
	for _, class := range children(root) {
		if kind(class) == "decorated_definition" {
			class = field(class, "definition")
		}
		if kind(class) != "class_definition" {
			continue
		}
		owner := s.text(field(class, "name"))
		if _, exists := m.bases[owner]; exists {
			m.bases[owner] = ""
			continue
		}
		m.bases[owner] = ""
		if bases := children(field(class, "superclasses")); len(bases) == 1 && kind(bases[0]) == "identifier" {
			m.bases[owner] = s.text(bases[0])
		}
		for _, member := range children(field(class, "body")) {
			decorated := kind(member) == "decorated_definition"
			if decorated {
				member = field(member, "definition")
			}
			if kind(member) != "function_definition" {
				continue
			}
			u := byStart[int(member.StartByte())]
			if u == nil {
				continue
			}
			if !u.test {
				rawMethod := u.name
				if rawMethod == "__bool__" || rawMethod == "__len__" {
					m.truthHooks[owner] = true
				}
				u.owner = owner
				u.name = owner + "." + u.name
				if decorated || len(u.params) == 0 {
					u.unknown = true
					continue
				}
				u.params = u.params[1:]
			}
			args := children(field(member, "parameters"))
			if len(args) > 0 && kind(args[0]) == "identifier" {
				m.classes[u.Start] = classScope{owner, s.text(args[0])}
			}
		}
	}
}

func (p *program) pythonMethod(caller *unit, name string) *unit {
	m := p.files[caller.Path]
	scope := m.classes[caller.Start]
	prefix, method, ok := strings.Cut(name, ".")
	if !ok || prefix != scope.receiver {
		return nil
	}
	owner := scope.owner
	for i := 0; i < 16 && owner != ""; i++ {
		if candidate, present := p.defs[caller.Path+"\x00"+owner+"."+method]; present {
			return candidate
		}
		owner = m.bases[owner]
	}
	return nil
}

func (s source) jsClasses(root *node, m *module) {
	byStart := map[int]*unit{}
	for i := range m.defs {
		u := &m.defs[i]
		byStart[u.Start] = u
	}
	if m.bases == nil {
		m.bases = map[string]string{}
	}
	var visit func(*node)
	visit = func(n *node) {
		for _, stmt := range children(n) {
			class := stmt
			if kind(class) == "export_statement" {
				for _, c := range children(class) {
					if kind(c) == "class_declaration" {
						class = c
						break
					}
				}
			}
			if kind(class) != "class_declaration" {
				continue
			}
			owner := s.text(field(class, "name"))
			if owner == "" {
				continue
			}
			if _, exists := m.bases[owner]; exists {
				m.bases[owner] = ""
				continue
			}
			m.bases[owner] = ""
			for _, c := range children(class) {
				if kind(c) == "class_heritage" {
					for _, h := range children(c) {
						if kind(h) == "extends_clause" && h.NamedChildCount() >= 1 && kind(h.NamedChild(0)) == "identifier" {
							m.bases[owner] = s.text(h.NamedChild(0))
						} else if kind(h) == "identifier" {
							m.bases[owner] = s.text(h)
						}
					}
				}
			}
			body := field(class, "body")
			for _, member := range children(body) {
				if kind(member) != "method_definition" {
					continue
				}
				u := byStart[int(member.StartByte())]
				if u == nil || u.test {
					continue
				}
				u.owner = owner
				u.name = owner + "." + u.name
			}
		}
	}
	visit(root)
}

func (s source) goMethods(root *node, m *module) {
	byStart := map[int]*unit{}
	for i := range m.defs {
		u := &m.defs[i]
		byStart[u.Start] = u
	}
	for _, stmt := range children(root) {
		if kind(stmt) != "method_declaration" {
			continue
		}
		u := byStart[int(stmt.StartByte())]
		if u == nil || u.test {
			continue
		}
		recv := field(stmt, "receiver")
		if recv == nil || recv.NamedChildCount() == 0 {
			continue
		}
		typ := field(recv.NamedChild(0), "type")
		for kind(typ) == "pointer_type" && typ.NamedChildCount() > 0 {
			typ = typ.NamedChild(0)
		}
		if kind(typ) == "generic_type" {
			typ = field(typ, "type")
		}
		if kind(typ) == "type_identifier" {
			u.owner = s.text(typ)
		}
	}
}

// Use the lexical module path rather than flattening unrelated nested
// modules. Only direct references and explicit super imports are modeled.
func rustScopes(s source, root *node, m *module) {
	byStart := map[int]*unit{}
	for i := range m.defs {
		u := &m.defs[i]
		byStart[u.Start] = u
	}
	var walk func(*node, string, int)
	walk = func(body *node, scope string, depth int) {
		if depth > 32 {
			return
		}
		for _, child := range children(body) {
			switch kind(child) {
			case "const_item", "static_item":
				m.globals = append(m.globals, scope+"\x00"+s.text(field(child, "name")))
			case "function_item":
				if u := byStart[int(child.StartByte())]; u != nil {
					u.scope = scope
				}
			case "mod_item":
				if nested := field(child, "body"); nested != nil {
					walk(nested, scope+"::"+s.text(field(child, "name")), depth+1)
				}
			case "impl_item":
				if nested := field(child, "body"); nested != nil {
					walk(nested, scope, depth+1)
				}
			case "use_declaration":
				arg := field(child, "argument")
				local := ""
				if kind(arg) == "use_as_clause" {
					local = s.text(field(arg, "alias"))
					arg = field(arg, "path")
				}
				if kind(arg) == "use_wildcard" && s.text(arg) == "super::*" {
					m.imports[scope+"\x00*"] = "super::"
					continue
				}
				if kind(arg) == "scoped_use_list" && kind(field(arg, "path")) == "super" {
					if list := field(arg, "list"); list != nil {
						for _, item := range children(list) {
							itemLocal := ""
							itemName := ""
							switch kind(item) {
							case "identifier":
								itemName = s.text(item)
								itemLocal = itemName
							case "use_as_clause":
								if kind(field(item, "path")) == "identifier" {
									itemName = s.text(field(item, "path"))
									itemLocal = s.text(field(item, "alias"))
								}
							}
							if itemName == "" || itemLocal == "" {
								continue
							}
							key := scope + "\x00" + itemLocal
							if _, ok := m.imports[key]; ok {
								m.imports[key] = ""
							} else {
								m.imports[key] = "super::" + itemName
							}
						}
					}
					continue
				}
				if kind(arg) != "scoped_identifier" || kind(field(arg, "path")) != "super" {
					continue
				}
				name := s.text(field(arg, "name"))
				if local == "" {
					local = name
				}
				key := scope + "\x00" + local
				if _, ok := m.imports[key]; ok {
					m.imports[key] = ""
				} else {
					m.imports[key] = "super::" + name
				}
			}
		}
	}
	walk(root, s.path, 0)
}
func (p *program) rustKey(u *unit, name string) string {
	scope := u.scope
	imports := p.files[u.Path].imports
	key := scope + "\x00" + name
	if ref, ok := imports[key]; ok {
		name = ref
	} else if _, ok := p.defs[key]; ok || p.globals[key] {
		return key
	} else if !strings.Contains(name, "::") && imports[scope+"\x00*"] != "" {
		name = "super::" + name
	}
	for strings.HasPrefix(name, "super::") {
		if scope == u.Path {
			return ""
		}
		i := strings.LastIndex(scope, "::")
		if i < 0 {
			return ""
		}
		scope = scope[:i]
		name = strings.TrimPrefix(name, "super::")
	}
	return scope + "\x00" + name
}

// moduleBinding reports whether name still denotes the file's own import or
// definition in this frame.
func (f doubleTracker) moduleBinding(name string) bool {
	if slices.Contains(f.u.params, name) || f.reassigned[name] || f.invalid[name] {
		return false
	}
	v := f.vars[name]
	return v == nil || v.Kind == "id" && v.Raw == name && !v.Unknown
}

// calleePath names the storage a dotted name reads, and its member.
func (f doubleTracker) calleePath(name string) (path, attr string) {
	base, rest, dotted := strings.Cut(name, ".")
	attr = lastMemberSegment(name)
	if base == "" || strings.ContainsAny(name, "()[] ") || !f.moduleBinding(base) {
		return "", attr
	}
	if f.u.lang == "py" {
		if !dotted {
			return f.p.pythonModuleName(f.u.Path) + "." + name, attr
		}
		if target := f.p.files[f.u.Path].pyImports[base]; target != "" {
			return f.p.pythonAbsolute(f.u.Path, target) + "." + rest, attr
		}
		return "", attr
	}
	imported, isImport := f.p.files[f.u.Path].imports[base]
	switch {
	case !dotted && !isImport:
		return "local:" + f.u.Path + "\x00" + name, attr
	case !dotted:
		module, symbol, _ := strings.Cut(imported, "\x00")
		return "named:" + module + "\x00" + symbol, symbol
	case strings.HasSuffix(imported, "\x00*") && !strings.Contains(rest, "."):
		return strings.TrimSuffix(imported, "*") + rest, attr
	}
	return "", attr
}

func (f doubleTracker) webTarget(v *Value) doubleTarget {
	t := doubleTarget{object: v.Args[0].Raw}
	t.attr, _ = v.Args[1].StringValue()
	if t.attr == "" {
		return t
	}
	name := t.object + "." + t.attr
	if t.path, _ = f.calleePath(name); t.path != "" {
		t.unit = f.p.resolve(f.u, name)
	}
	return t
}

func (f doubleTracker) pythonTarget(v *Value) doubleTarget {
	var t doubleTarget
	switch form, _, _ := strings.Cut(v.double, ";"); {
	case form == doublePath && len(v.Args) > 0:
		spec, _ := v.Args[0].StringValue()
		if _, attr, ok := cutLast(spec); ok {
			t.path, t.attr = spec, attr
		}
	case form == doubleObject && len(v.Args) > 1:
		t.object = v.Args[0].Raw
		if t.attr, _ = v.Args[1].StringValue(); t.attr != "" {
			t.path, _ = f.calleePath(t.object + "." + t.attr)
		}
	}
	if t.path != "" {
		t.unit = f.p.pythonDefinition(f.u.Path, t.path)
	}
	return t
}

func sameDoubleTarget(a, b doubleTarget) certainty {
	if a.path != "" && a.path == b.path {
		return proven
	}
	if a.attr != "" && b.attr != "" && a.attr != b.attr {
		return never
	}
	return possible
}

// matchesCall compares the patched storage with the one the call read.
func (f doubleTracker) matchesCall(t doubleTarget, v *Value, o *Operation) certainty {
	if o.Target == "" || t.attr == "" {
		return possible
	}
	target := f.callTarget(v)
	path, attr := f.calleePath(v.Name)
	if path != "" && path == t.path {
		return proven
	}
	if target != nil {
		if owner, method := unitOwnerMethod(target); owner != "" {
			// Instances find the method on the class that defines it.
			if t.unit == target && (f.u.lang != "py" || f.importsModuleOf(t.path)) {
				return proven
			}
			if t.attr == method || t.attr == owner || t.unit == nil && t.attr[0] >= 'A' && t.attr[0] <= 'Z' {
				return possible
			}
			return never
		}
	}
	if f.u.lang == "py" {
		if t.attr != attr {
			if slices.Contains(strings.Split(path, "."), t.attr) {
				return possible
			}
			return never
		}
		if path == "" || t.path == "" {
			return possible
		}
		patched, read := f.p.pythonModuleFile(f.u.Path, t.path), f.p.pythonModuleFile(f.u.Path, path)
		if patched != "" && read != "" && patched != read {
			return never
		}
		return possible
	}
	if t.attr != attr || strings.HasPrefix(path, "local:") {
		return never
	}
	if t.unit != nil && target != nil && t.unit != target {
		return never
	}
	return possible
}

// importsModuleOf reports that this file imports a prefix of path by the same
// dotted name, so both reach one module object.
func (f doubleTracker) importsModuleOf(path string) bool {
	for _, target := range f.p.files[f.u.Path].pyImports {
		if target != "" && strings.HasPrefix(path, f.p.pythonAbsolute(f.u.Path, target)+".") {
			return true
		}
	}
	return false
}

// pythonModuleName follows __init__.py files, which define the package a
// module belongs to.
func (p *program) pythonModuleName(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".py")
	pkg := p.pythonPackage(filepath.Dir(path))
	if name == "__init__" {
		return pkg
	}
	if pkg == "" {
		return name
	}
	return pkg + "." + name
}

func (p *program) pythonPackage(dir string) string {
	var parts []string
	for dir != "." && dir != "/" {
		if _, ok := p.files[filepath.ToSlash(filepath.Join(dir, "__init__.py"))]; !ok {
			break
		}
		parts = append([]string{filepath.Base(dir)}, parts...)
		dir = filepath.Dir(dir)
	}
	return strings.Join(parts, ".")
}

// pythonAbsolute rewrites a relative import against the importing package.
func (p *program) pythonAbsolute(path, target string) string {
	rest := strings.TrimLeft(target, ".")
	dots := len(target) - len(rest)
	if dots == 0 {
		return target
	}
	dir := filepath.Dir(path)
	for range dots - 1 {
		dir = filepath.Dir(dir)
	}
	if pkg := p.pythonPackage(dir); pkg != "" {
		return pkg + "." + rest
	}
	return "<" + filepath.ToSlash(dir) + ">." + rest
}

// pythonModuleFile finds the one tracked module holding a dotted binding.
// Import roots are unknown, so each ancestor directory of the importing file
// is a candidate and two matches settle nothing.
func (p *program) pythonModuleFile(from, path string) string {
	file, _ := p.pythonSplit(from, path)
	return file
}

func (p *program) pythonSplit(from, path string) (file, member string) {
	module := path
	for {
		parent, _, ok := cutLast(module)
		if !ok {
			return "", ""
		}
		module = parent
		found := map[string]bool{}
		rel := strings.ReplaceAll(module, ".", "/")
		for dir := filepath.Dir(from); ; dir = filepath.Dir(dir) {
			for _, root := range []string{dir, filepath.Join(dir, "src")} {
				for _, tail := range []string{rel + ".py", rel + "/__init__.py"} {
					candidate := filepath.ToSlash(filepath.Join(root, tail))
					if _, ok := p.files[candidate]; ok {
						found[candidate] = true
					}
				}
			}
			if dir == "." || dir == "/" {
				break
			}
		}
		if len(found) > 1 {
			return "", ""
		}
		for candidate := range found {
			return candidate, path[len(module)+1:]
		}
	}
}

func (p *program) pythonDefinition(from, path string) *unit {
	file, member := p.pythonSplit(from, path)
	if file == "" {
		return nil
	}
	if strings.Contains(member, ".") {
		return p.methods[file+"\x00"+member]
	}
	return p.defs[p.fileScope(file)+"\x00"+member]
}
