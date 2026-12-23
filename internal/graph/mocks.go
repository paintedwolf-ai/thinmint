package graph

import (
	"path/filepath"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Constructor bindings link a particular local callable to its configuration.
// Avoid assuming arbitrary chains or extra keywords leave the response intact.
func (b *builder) mockAssignment(left, right *node, at Span) (event, bool) {
	if b.adapter.mockAssignment == nil || kind(left) != "identifier" || (kind(right) != "call_expression" && kind(right) != "call") {
		return event{}, false
	}
	fn := field(right, "function")
	args := children(field(right, "arguments"))
	if len(args) != 1 {
		return event{}, false
	}
	base, _, _ := strings.Cut(b.text(fn), ".")
	if b.shadow[base] {
		return event{}, false
	}
	return b.adapter.mockAssignment(b, left, right, fn, args, at)
}

func (f *frame) setupMock(e event) {
	f.state++
	if len(e.args) != 1 {
		delete(f.mocks, f.vars[e.name])
		f.test.constructUnknown("unsupported mock arguments", e.at)
		return
	}
	arg := f.resolve(e.args[0])
	v := &Value{Span: e.at, Kind: "call", Name: e.name, Raw: e.name, Args: []*Value{arg}, Deps: []*Value{arg}}
	o := &Operation{Span: e.at, Name: e.name, MockSetup: true, Arguments: v.Args, Results: []*Value{v}, AsyncResponse: e.variant == "mockResolvedValue"}
	v.Origin = o
	// Keep the configuration attached to the receiver through aliases.
	receiver := f.vars[e.name]
	if e.declare || receiver == nil {
		receiver = v
		f.vars[e.name] = v
	}
	if !receiver.Unknown {
		f.mocks[receiver] = v
	}
	f.add(v)
	f.test.Operations = append(f.test.Operations, o)
	f.steps = append(f.steps, instruction{at: e.at, operation: o})
}

func hasSpecKeyword(args []*Value) bool {
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, "spec=") || strings.HasPrefix(raw, "spec ") ||
			strings.HasPrefix(raw, "spec_set=") || strings.HasPrefix(raw, "spec_set ") {
			return true
		}
	}
	return false
}

func hasDoubleConfigKeyword(args []*Value) bool {
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, "return_value=") || strings.HasPrefix(raw, "return_value ") ||
			strings.HasPrefix(raw, "side_effect=") || strings.HasPrefix(raw, "side_effect ") {
			return true
		}
	}
	return false
}

func hasDoubleAttrKeyword(args []*Value, name string) bool {
	if name == "" {
		return false
	}
	for _, a := range args {
		raw := strings.TrimSpace(a.Raw)
		if strings.HasPrefix(raw, name+"=") || strings.HasPrefix(raw, name+" ") {
			return true
		}
	}
	return false
}

func isPythonMockIntrospection(name string) bool {
	switch name {
	case "call_count", "called", "call_args", "call_args_list", "mock_calls", "method_calls", "await_count", "await_args", "await_args_list":
		return true
	}
	return false
}

func stripGenerics(name string) string {
	if i := strings.IndexByte(name, '<'); i >= 0 {
		return name[:i]
	}
	return name
}

func lastMemberSegment(name string) string {
	for _, sep := range []string{"->", "::", "."} {
		if i := strings.LastIndex(name, sep); i >= 0 {
			name = name[i+len(sep):]
		}
	}
	return stripGenerics(name)
}

func (f *frame) resolveDoubleCall(v *Value, o *Operation) bool {
	mod := f.p.files[f.u.Path]
	switch f.u.lang {
	case "py":
		base, _, _ := strings.Cut(v.Name, ".")
		if f.vars[base] != nil || f.p.resolve(f.u, v.Name) != nil {
			break
		}
		if entry, ok := f.p.pythonImportEntry(f.u.Path, v.Name); ok {
			switch entry.Effect {
			case fw.Double:
				v.Double = true
				v.DoubleConfigured = hasDoubleConfigKeyword(v.Args)
				v.DoubleAutoMembers = entry.AutoMembers && !hasSpecKeyword(v.Args)
				o.MockSetup = true
				o.Target = "double:" + v.Name
				return true
			case fw.Wildcard:
				v.Wildcard = true
				o.Pure = true
				o.Target = "wildcard:" + v.Name
				return true
			case fw.ScopedState:
				if target := f.resolvePatchArgs(v.Name, v.Args); target != nil {
					o.PatchTarget = target.Path + ":" + strconv.Itoa(target.Start)
					o.MockSetup = true
					o.Target = "patch:" + v.Name
					return true
				}
				o.Target = "scoped_state:" + v.Name
				return true
			}
		}
		if v.Name == "monkeypatch.setattr" && len(v.Args) >= 2 {
			if target := f.resolvePatchArgs(v.Name, v.Args); target != nil {
				o.PatchTarget = target.Path + ":" + strconv.Itoa(target.Start)
				o.MockSetup = true
				o.Target = "patch:" + v.Name
				return true
			}
		}
	case "js", "ts", "tsx":
		base, method, hasDot := strings.Cut(v.Name, ".")
		if hasDot && f.vars[base] == nil {
			if (base == "jest" || base == "vi") && method == "spyOn" && len(v.Args) >= 2 {
				if target := f.resolvePatchArgs(v.Name, v.Args); target != nil {
					o.PatchTarget = target.Path + ":" + strconv.Itoa(target.Start)
					o.MockSetup = true
					o.Target = "patch:" + v.Name
					return true
				}
			}
			if base == "expect" {
				if t, _, ok := f.p.fw.Role(f.u.lang, "expect"); ok {
					if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + v.Name
						return true
					}
				}
			}
			if _, _, e, ok := f.p.fw.Name(f.u.lang, fw.Global, base, method); ok && e.Effect == fw.Double {
				v.Double = true
				v.DoubleAutoMembers = e.AutoMembers
				o.MockSetup = true
				o.Target = "double:" + v.Name
				return true
			}
			if imp := mod.imports[base]; imp != "" {
				if _, _, e, ok := f.p.fw.Name(f.u.lang, fw.Import, imp, method); ok && e.Effect == fw.Double {
					v.Double = true
					v.DoubleAutoMembers = e.AutoMembers
					o.MockSetup = true
					o.Target = "double:" + v.Name
					return true
				}
			}
		}
	case "java", "kt":
		if f.resolveJVMDoubleCall(mod, v, o) {
			return true
		}
	case "cs":
		if strings.Contains(mod.framework, "moq") {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "Moq"); ok {
				if ctor, isNew := strings.CutPrefix(v.Name, "new "); isNew {
					base := stripGenerics(ctor)
					if e, listed := t.Names[base]; listed && e.Effect == fw.Double {
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + base
						return true
					}
				}
				method := lastMemberSegment(v.Name)
				if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
					o.Pure = true
					o.Target = "wildcard:" + method
					return true
				}
			}
		}
	case "rb":
		if strings.Contains(mod.framework, "rspec") {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Global, "RSpec"); ok {
				if e, listed := t.Names[v.Name]; listed {
					switch e.Effect {
					case fw.Double:
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + v.Name
						return true
					case fw.Wildcard:
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + v.Name
						return true
					}
				}
			}
		}
		if strings.Contains(mod.framework, "minitest") {
			if v.Name == "Minitest::Mock.new" || v.Name == "MiniTest::Mock.new" {
				v.Double = true
				o.MockSetup = true
				o.Target = "double:Minitest::Mock"
				return true
			}
		}
	case "php":
		if strings.Contains(mod.framework, "phpunit") {
			method := lastMemberSegment(v.Name)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Receiver, "$this"); ok {
				if e, listed := t.Names[method]; listed {
					switch e.Effect {
					case fw.Double:
						v.Double = true
						v.DoubleAutoMembers = e.AutoMembers
						o.MockSetup = true
						o.Target = "double:" + method
						return true
					case fw.Wildcard:
						v.Wildcard = true
						o.Pure = true
						o.Target = "wildcard:" + method
						return true
					}
				}
			}
		}
	case "cpp":
		if strings.Contains(mod.framework, "gmock") {
			method := lastMemberSegment(v.Name)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "gmock/gmock.h"); ok {
				if e, listed := t.Names[method]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
					o.Pure = true
					o.Target = "wildcard:" + method
					return true
				}
			}
		}
	}
	if recv := f.vars[v.Name]; recv != nil && recv.Double {
		o.Target = "double:" + v.Name
		configured := recv.DoubleConfigured || f.configuredDoubles[v.Name]
		if cfg := f.configuredMockOps[v.Name]; cfg != nil {
			o.Configuration = cfg
		}
		v.DoubleConfigured = configured
		v.Double = recv.DoubleAutoMembers && !configured
		v.DoubleAutoMembers = recv.DoubleAutoMembers && !configured
		return true
	}
	if base, method, hasDot := strings.Cut(v.Name, "."); hasDot {
		if recv := f.vars[base]; recv != nil {
			if recv.Double && recv.DoubleAutoMembers {
				o.Target = "double:" + v.Name
				configured := f.configuredDoubles[v.Name] || f.configuredDoubles[base] || hasDoubleAttrKeyword(recv.Args, method)
				if cfg := f.configuredMockOps[v.Name]; cfg != nil {
					o.Configuration = cfg
				} else if cfg := f.configuredMockOps[base]; cfg != nil {
					o.Configuration = cfg
				}
				v.DoubleConfigured = configured
				v.Double = true
				v.DoubleAutoMembers = !configured
				return true
			}
			for _, p := range recv.Args {
				if p.Kind == "pair" && p.Name == method && len(p.Args) == 2 && p.Args[1].Double {
					o.Target = "double:" + v.Name
					v.Double = p.Args[1].DoubleAutoMembers
					v.DoubleAutoMembers = p.Args[1].DoubleAutoMembers
					return true
				}
			}
		}
	}
	if recv := v.Receiver; recv != nil && f.plainDoubles[recv] && !recv.DoubleConfigured && !recv.Unknown {
		base, _, _ := strings.Cut(v.Name, ".")
		if !f.configuredDoubles[v.Name] && !f.configuredDoubles[base] {
			o.Target = "double:" + v.Name
			return true
		}
	}
	return false
}

// resolveJVMDoubleCall resolves Java and Kotlin Mockito double and wildcard
// calls through the file's import index rather than file-wide framework labels,
// rejecting local shadows, receiver variables, and ambiguous wildcard imports.
func (f *frame) resolveJVMDoubleCall(mod module, v *Value, o *Operation) bool {
	obj, method := "", stripGenerics(v.Name)
	if dot := strings.LastIndexByte(v.Name, '.'); dot > 0 {
		obj = v.Name[:dot]
		method = stripGenerics(v.Name[dot+1:])
	}
	if method == "" {
		return false
	}
	if obj == "" {
		if f.vars[method] != nil {
			return false
		}
	} else {
		base, _, _ := strings.Cut(obj, ".")
		if f.vars[base] != nil {
			return false
		}
	}
	src := source{lang: f.u.lang, fw: f.p.fw}
	var (
		t  *fw.Table
		e  fw.Entry
		ok bool
	)
	switch f.u.lang {
	case "java":
		idx := mod.javaImports
		if idx == nil {
			return false
		}
		t, _, e, _, ok = idx.resolveCall(src, obj, method)
		if !ok || t == nil || t.Framework != "mockito" {
			return false
		}
		if obj == "" {
			if _, explicit := idx.statics[method]; !explicit && idx.hasUnboundStaticWildcard(src) {
				return false
			}
		} else if !strings.Contains(obj, ".") {
			if _, explicit := idx.types[obj]; !explicit && idx.hasUnboundTypeWildcard(src, obj) {
				return false
			}
		}
	case "kt":
		idx := mod.kotlinImports
		if idx == nil {
			return false
		}
		t, _, e, _, ok = idx.resolveCall(src, obj, method)
		if !ok || t == nil || t.Framework != "mockito" {
			return false
		}
		if obj == "" {
			if _, explicit := idx.imports[method]; !explicit && idx.hasUnboundWildcard(src, "") {
				return false
			}
		} else if !strings.Contains(obj, ".") {
			if _, explicit := idx.imports[obj]; !explicit && idx.hasUnboundWildcard(src, obj) {
				return false
			}
		}
	default:
		return false
	}
	switch e.Effect {
	case fw.Double:
		v.Double = true
		v.DoubleAutoMembers = e.AutoMembers
		v.DoubleConfigured = len(v.Args) != 1
		o.MockSetup = true
		o.Target = "double:" + method
		if !v.DoubleConfigured {
			f.plainDoubles[v] = true
		}
		return true
	case fw.Wildcard:
		v.Wildcard = true
		o.Pure = true
		o.Target = "wildcard:" + method
		return true
	}
	return false
}

func (f *frame) resolveWildcardValue(v *Value) {
	mod := f.p.files[f.u.Path]
	switch f.u.lang {
	case "py":
		base, _, _ := strings.Cut(v.Raw, ".")
		if f.vars[base] != nil {
			return
		}
		if entry, ok := f.p.pythonImportEntry(f.u.Path, v.Raw); ok && entry.Effect == fw.Wildcard {
			v.Wildcard = true
		}
	case "rb":
		if strings.Contains(mod.framework, "rspec") && f.vars[v.Raw] == nil {
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Global, "RSpec"); ok {
				if e, listed := t.Names[v.Raw]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
				}
			}
		}
	case "cpp":
		if strings.Contains(mod.framework, "gmock") {
			name := lastMemberSegment(v.Raw)
			if t, _, ok := f.p.fw.Bound(f.u.lang, fw.Import, "gmock/gmock.h"); ok {
				if e, listed := t.Names[name]; listed && e.Effect == fw.Wildcard {
					v.Wildcard = true
				}
			}
		}
	}
}

func isValueCheckKind(kind string) bool {
	switch kind {
	case "equal", "identity", "subset", "contains", "pattern", "allclose", "array_equal", "numpy_equal":
		return true
	}
	return false
}

func (f *frame) resolvePatchArgs(fn string, args []*Value) *unit {
	if len(args) == 0 {
		return nil
	}
	var spec string
	if strings.HasSuffix(fn, ".object") || strings.HasSuffix(fn, ".setattr") || strings.HasSuffix(fn, ".spyOn") {
		if len(args) < 2 {
			return nil
		}
		attr, ok := args[1].StringValue()
		if !ok || attr == "" {
			return nil
		}
		spec = args[0].Raw + "." + attr
	} else {
		s, ok := args[0].StringValue()
		if !ok || s == "" {
			return nil
		}
		spec = s
	}
	return f.resolvePatchTarget(spec)
}

func (f *frame) resolvePatchTarget(spec string) *unit {
	if u := f.p.resolve(f.u, spec); u != nil {
		return u
	}
	dot := strings.LastIndexByte(spec, '.')
	if dot <= 0 || dot+1 >= len(spec) {
		return nil
	}
	modSpec, sym := spec[:dot], spec[dot+1:]
	relSuffix := strings.ReplaceAll(modSpec, ".", "/")
	var matched *unit
	for path, mod := range f.p.files {
		stem := strings.TrimSuffix(path, filepath.Ext(path))
		if stem != relSuffix && !strings.HasSuffix(stem, "/"+relSuffix) && filepath.Base(stem) != modSpec {
			continue
		}
		for i := range mod.defs {
			u := &mod.defs[i]
			if u.name == sym {
				if matched != nil {
					return nil
				}
				matched = u
			}
		}
	}
	return matched
}
