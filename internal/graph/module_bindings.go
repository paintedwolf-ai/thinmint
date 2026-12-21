package graph

import "strings"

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
func (s source) rustScopes(root *node, m *module) {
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
