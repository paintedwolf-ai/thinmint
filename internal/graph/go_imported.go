package graph

import (
	"path/filepath"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (u *unit) handle() string {
	return u.testingParam
}

// Only an imported package and a bound test handle establish the matcher.
// Keep the handle outside the assertion operands, including inside helpers.
func (b *builder) goImported(u *unit, n *node, name string) (event, bool) {
	alias, method, qualified := strings.Cut(name, ".")
	if !qualified {
		return event{}, false
	}
	t, bind, ok := b.fw.Bound(b.lang, fw.Import, b.goPackages[alias])
	if !ok || len(t.Names) == 0 && t.Unlisted == nil {
		return event{}, false
	}
	args := children(field(n, "arguments"))
	if bind.HandleFirst {
		if b.shadow[alias] || len(args) < 2 || u.handle() == "" || b.text(args[0]) != u.handle() || u.rebound {
			return event{op: "unknown", name: "unresolved assertion receiver"}, true
		}
		args = args[1:]
	}
	e, listed := t.Names[method]
	if !listed {
		return event{op: "check", name: "condition"}, true
	}
	x := b.apply(e, args)
	if x.op == "check" {
		x.fatal = bind.Fatal
	}
	return x, true
}

const goMockRole = "go-mock"

// goMockTypes records the struct types that embed a framework mock, whose
// methods they promote.
func goMockTypes(s source, root *node, m *module) {
	var imports map[string]string
	for _, decl := range children(root) {
		if kind(decl) != "type_declaration" {
			continue
		}
		for _, spec := range children(decl) {
			body := field(spec, "type")
			if kind(spec) != "type_spec" || kind(body) != "struct_type" {
				continue
			}
			traverse(body, func(n *node) bool {
				if kind(n) != "field_declaration" {
					return kind(n) == "struct_type" || kind(n) == "field_declaration_list"
				}
				if field(n, "name") != nil {
					return false
				}
				if imports == nil {
					imports = s.goImports(root)
				}
				alias, name, ok := strings.Cut(s.text(field(n, "type")), ".")
				if ok && s.fw.Export(s.lang, fw.Import, imports[alias], name) == goMockRole {
					if m.bases == nil {
						m.bases = map[string]string{}
					}
					m.bases[s.text(field(spec, "name"))] = imports[alias]
				}
				return false
			})
		}
	}
}

// goMockVerification records a call such as service.AssertExpectations(t) as
// a check when the receiver is known to be a framework mock and the call gets
// the testing handle.
func goMockVerification(f *frame, e event, v *Value) bool {
	alias, method, ok := strings.Cut(v.Name, ".")
	if f.u.lang != "go" || !ok || len(v.Args) == 0 || !v.Args[0].IsTestingHandle() {
		return false
	}
	recv := f.vars[alias]
	if recv == nil || f.invalid[alias] || f.reassigned[alias] {
		return false
	}
	t, _, bound := f.p.fw.Bound("go", fw.Import, goMockPackage(f, strings.TrimPrefix(constructedTypeName("go", recv), "&")))
	if !bound {
		return false
	}
	entry, listed := t.Names[method]
	if !listed || entry.Effect != fw.Interaction {
		return false
	}
	ops := append([]*Value{recv}, v.Args[1:]...)
	(checkRecorder{f}).recordCheck(event{op: "check", name: entry.Kind, at: e.at, expr: v.Raw, fatal: entry.Fatal}, ops)
	return true
}

// goMockPackage returns the import path of the mock that typ is or embeds.
func goMockPackage(f *frame, typ string) string {
	own := f.p.files[f.u.Path]
	if alias, name, qualified := strings.Cut(typ, "."); qualified {
		if path := own.imports[alias]; f.p.fw.Export("go", fw.Import, path, name) == goMockRole {
			return path
		}
		return ""
	}
	if typ == "" {
		return ""
	}
	if base := own.bases[typ]; base != "" {
		return base
	}
	for path, m := range f.p.files {
		if m.pkg == own.pkg && m.bases[typ] != "" && Language(path) == "go" && filepath.Dir(path) == filepath.Dir(f.u.Path) {
			return m.bases[typ]
		}
	}
	return ""
}
