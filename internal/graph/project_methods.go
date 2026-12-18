package graph

import (
	"path/filepath"
	"strings"
)

// buildMethodIndex indexes concrete tracked types and their methods across
// the program. Collisions store sentinel zero/nil values so ambiguous lookups
// stay unknown.
func (p *program) buildMethodIndex() {
	p.types = map[string]string{}
	p.methods = map[string]*unit{}
	addType := func(key, file string) {
		if prev, exists := p.types[key]; exists {
			if prev != file {
				p.types[key] = ""
			}
			return
		}
		p.types[key] = file
	}
	addMethod := func(key string, u *unit) {
		if prev, exists := p.methods[key]; exists {
			if prev != u {
				p.methods[key] = nil
			}
			return
		}
		p.methods[key] = u
	}

	for file, m := range p.files {
		scope := ""
		if len(m.defs) > 0 {
			scope = m.defs[0].scope
		}
		if scope == "" && Language(file) == "go" {
			scope = filepath.Dir(file)
		}
		for owner := range m.bases {
			addType(file+"\x00"+owner, file)
			if scope != "" {
				addType(scope+"\x00"+owner, file)
			}
		}
		for i := range m.defs {
			u := &m.defs[i]
			if u.test {
				continue
			}
			owner, method := unitOwnerMethod(u)
			if owner == "" || method == "" {
				continue
			}
			addType(file+"\x00"+owner, file)
			if u.scope != "" {
				addType(u.scope+"\x00"+owner, file)
			}
			addMethod(file+"\x00"+owner+"."+method, u)
			if u.scope != "" {
				addMethod(u.scope+"\x00"+owner+"."+method, u)
			}
		}
	}
}

func unitOwnerMethod(u *unit) (owner, method string) {
	if u.owner != "" {
		method = u.name
		if _, after, ok := strings.Cut(method, "."); ok {
			method = after
		} else if _, after, ok := strings.Cut(method, "::"); ok {
			method = after
		}
		return u.owner, method
	}
	if left, right, ok := strings.Cut(u.name, "::"); ok && left != "" && right != "" {
		if idx := strings.LastIndex(left, "::"); idx >= 0 {
			left = left[idx+2:]
		}
		return left, right
	}
	if left, right, ok := strings.Cut(u.name, "."); ok && left != "" && right != "" {
		if idx := strings.LastIndex(left, "."); idx >= 0 {
			left = left[idx+1:]
		}
		return left, right
	}
	return "", ""
}

// projectMethodTarget resolves recv.method(...) when recv is a local bound
// once to a constructor call or composite literal of a tracked project type.
func (f *frame) projectMethodTarget(v *Value) *unit {
	alias, method, ok := splitMemberCall(v.Name)
	if !ok || alias == "" || method == "" {
		return nil
	}
	if f.invalid[alias] || f.reassigned[alias] {
		return nil
	}
	recv := f.vars[alias]
	if recv == nil || recv.Unknown || recv.Killed || f.mocks[recv] != nil {
		return nil
	}
	rawType := constructedTypeName(f.u.lang, recv)
	if rawType == "" {
		return nil
	}
	typeFile, typeScope, owner := f.p.resolveTrackedType(f.u, rawType)
	if owner == "" {
		return nil
	}
	for i := 0; i < 16 && owner != ""; i++ {
		if typeFile != "" {
			if u, present := f.p.methods[typeFile+"\x00"+owner+"."+method]; present {
				return u
			}
		}
		if typeScope != "" {
			if u, present := f.p.methods[typeScope+"\x00"+owner+"."+method]; present {
				return u
			}
		}
		if typeFile == "" {
			break
		}
		owner = f.p.files[typeFile].bases[owner]
	}
	return nil
}

func splitMemberCall(name string) (alias, method string, ok bool) {
	if a, m, found := strings.Cut(name, "->"); found && !strings.Contains(m, "->") && !strings.Contains(m, ".") {
		return a, m, true
	}
	if a, m, found := strings.Cut(name, "."); found && !strings.Contains(m, ".") {
		return a, m, true
	}
	return "", "", false
}

func constructedTypeName(lang string, recv *Value) string {
	if recv.Constructed != "" {
		return stripTypeGenerics(recv.Constructed)
	}
	if recv.Kind != "call" || recv.Name == "" {
		return ""
	}
	if lang == "rb" {
		if base, ok := strings.CutSuffix(recv.Name, ".new"); ok {
			return stripTypeGenerics(base)
		}
		return ""
	}
	if lang == "rs" {
		if base, ok := strings.CutSuffix(recv.Name, "::new"); ok {
			return stripTypeGenerics(base)
		}
		return ""
	}
	if lang == "py" || lang == "kt" || lang == "swift" {
		return stripTypeGenerics(recv.Name)
	}
	return ""
}

func stripTypeGenerics(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '<'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimPrefix(s, "\\")
	return strings.TrimSpace(s)
}

func (p *program) resolveTrackedType(caller *unit, rawType string) (file, scope, owner string) {
	// 1. Same file.
	if f, ok := p.types[caller.Path+"\x00"+rawType]; ok {
		if f == "" {
			return "", "", ""
		}
		return f, caller.scope, rawType
	}
	// 2. Imported type (Python, JS/TS, Go pkg.Type).
	if key, imported := p.lookupImport(caller, rawType); imported {
		base, sym, ok := strings.Cut(key, "\x00")
		if ok && base != "" && sym != "" {
			var foundFile string
			for _, ext := range []string{"", ".ts", ".js", ".tsx", ".jsx", "/index.ts", "/index.js", ".py", "/__init__.py"} {
				cand := base + ext
				if f, exists := p.types[cand+"\x00"+sym]; exists {
					if f == "" || (foundFile != "" && foundFile != f) {
						return "", "", ""
					}
					foundFile = f
				}
			}
			if foundFile != "" {
				return foundFile, p.fileScope(foundFile), sym
			}
		}
	}
	if caller.lang == "go" {
		if pkgAlias, typeName, ok := strings.Cut(rawType, "."); ok {
			if impPath := p.files[caller.Path].imports[pkgAlias]; impPath != "" {
				var foundScope string
				for path := range p.files {
					if Language(path) != "go" {
						continue
					}
					dir := filepath.Dir(path)
					if dir != "." && (impPath == dir || strings.HasSuffix(impPath, "/"+dir)) {
						if f, exists := p.types[dir+"\x00"+typeName]; exists {
							if f == "" || (foundScope != "" && foundScope != dir) {
								return "", "", ""
							}
							foundScope = dir
						}
					}
				}
				if foundScope != "" {
					return "", foundScope, typeName
				}
			}
		}
	}
	// 3. Same scope (e.g. Go package directory or same-file/package scope).
	if caller.scope != "" {
		if f, ok := p.types[caller.scope+"\x00"+rawType]; ok {
			if f == "" {
				return "", "", ""
			}
			return f, caller.scope, rawType
		}
	}
	// 4. Short name fallback for JVM/C#/Ruby/PHP/Swift/C++ when unique in scope.
	if idx := strings.LastIndexAny(rawType, ".\\:"); idx >= 0 {
		short := rawType[idx+1:]
		if f, ok := p.types[caller.Path+"\x00"+short]; ok && f != "" {
			return f, caller.scope, short
		}
		if caller.scope != "" {
			if f, ok := p.types[caller.scope+"\x00"+short]; ok && f != "" {
				return f, caller.scope, short
			}
		}
	}
	return "", "", ""
}

func (p *program) fileScope(path string) string {
	m := p.files[path]
	if len(m.defs) > 0 {
		return m.defs[0].scope
	}
	if Language(path) == "go" {
		return filepath.Dir(path)
	}
	return ""
}

func (p *program) classHasTruthHook(file, owner string) bool {
	if file == "" || owner == "" {
		return false
	}
	m := p.files[file]
	for i := 0; i < 16 && owner != ""; i++ {
		if m.truthHooks[owner] {
			return true
		}
		owner = m.bases[owner]
	}
	return false
}

func isAsyncNode(s source, n *node) bool {
	if n == nil {
		return false
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if !c.IsNamed() && s.text(c) == "async" {
			return true
		}
	}
	return false
}
