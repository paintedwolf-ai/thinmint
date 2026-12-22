package graph

import (
	"path/filepath"
	"slices"
	"strings"
)

func (s source) collectInterfaces(root *node) map[string]bool {
	var out map[string]bool
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "interface_declaration", "protocol_declaration", "trait_item":
			if name := s.text(field(n, "name")); name != "" {
				if out == nil {
					out = map[string]bool{}
				}
				out[name] = true
			}
		case "type_spec":
			if typ := field(n, "type"); kind(typ) == "interface_type" {
				if name := s.text(field(n, "name")); name != "" {
					if out == nil {
						out = map[string]bool{}
					}
					out[name] = true
				}
			}
		}
		return true
	})
	return out
}

func (b *builder) cppObjectDecl(n *node) (event, bool) {
	typNode := field(n, "type")
	declNode := field(n, "declarator")
	if typNode == nil || declNode == nil {
		return event{}, false
	}
	typ := strings.TrimSpace(b.text(typNode))
	if typ == "" || typ == "auto" {
		return event{}, false
	}
	switch kind(declNode) {
	case "identifier":
		name := b.text(declNode)
		if name == "" {
			return event{}, false
		}
		b.shadow[name] = true
		return event{
			op:      "bind",
			declare: true,
			at:      b.span(n),
			names:   []string{name},
			args:    []term{{at: b.span(n), kind: "object", raw: b.text(n), ctorType: typ}},
		}, true
	case "init_declarator":
		val := field(declNode, "value")
		if val == nil {
			return event{}, false
		}
		if kind(val) == "initializer_list" || kind(val) == "argument_list" {
			id := cppDeclaratorIdent(field(declNode, "declarator"))
			if id == nil {
				return event{}, false
			}
			name := b.text(id)
			if name == "" {
				return event{}, false
			}
			b.shadow[name] = true
			return event{
				op:      "bind",
				declare: true,
				at:      b.span(n),
				names:   []string{name},
				args:    []term{{at: b.span(n), kind: "object", raw: b.text(n), ctorType: typ}},
			}, true
		}
	}
	return event{}, false
}

// buildMethodIndex indexes concrete tracked types and their methods across
// the program. Collisions store sentinel zero/nil values so ambiguous lookups
// stay unknown.
func (p *program) buildMethodIndex() {
	p.types = map[string]string{}
	p.typesByPkg = map[string]string{}
	p.typesByLang = map[string]string{}
	p.methods = map[string]*unit{}
	addTo := func(m map[string]string, key, file string) {
		if prev, exists := m[key]; exists {
			if prev != file {
				m[key] = ""
			}
			return
		}
		m[key] = file
	}
	addType := func(key, file string) {
		addTo(p.types, key, file)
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

	allInterfaces := map[string]bool{}
	for file, m := range p.files {
		lang := Language(file)
		for iface := range m.interfaces {
			allInterfaces[lang+"\x00"+iface] = true
		}
	}

	for file, m := range p.files {
		lang := Language(file)
		scope := ""
		if len(m.defs) > 0 {
			scope = m.defs[0].scope
		}
		if scope == "" && lang == "go" {
			scope = filepath.Dir(file)
		}
		registerOwner := func(owner, uScope string) {
			if owner == "" || allInterfaces[lang+"\x00"+owner] {
				return
			}
			addType(file+"\x00"+owner, file)
			if uScope != "" {
				addType(uScope+"\x00"+owner, file)
			}
			if m.pkg != "" {
				addTo(p.typesByPkg, lang+"\x00"+m.pkg+"\x00"+owner, file)
			}
			addTo(p.typesByLang, lang+"\x00"+owner, file)
		}
		for owner := range m.bases {
			registerOwner(owner, scope)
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
			registerOwner(owner, u.scope)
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

func (f *frame) callTarget(v *Value) *unit {
	alias, _, qualified := strings.Cut(v.Name, ".")
	if ad := adapterFor(f.u.lang); ad.callTarget != nil && qualified {
		return ad.callTarget(f, v)
	}
	if (f.vars[alias] != nil && (f.vars[alias].Kind != "id" || f.vars[alias].Constructed != "")) || strings.Contains(v.Name, "->") {
		return f.projectMethodTarget(v)
	}
	if u := f.p.resolve(f.u, v.Name); u != nil {
		return u
	}
	if f.vars[alias] == nil {
		return f.projectStaticTarget(v)
	}
	return nil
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

func (f *frame) projectStaticTarget(v *Value) *unit {
	typeName, method, ok := splitStaticCall(v.Name)
	if !ok || typeName == "" || method == "" {
		return nil
	}
	typeFile, typeScope, owner := f.p.resolveTrackedType(f.u, typeName)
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

func splitStaticCall(name string) (typeName, method string, ok bool) {
	if i := strings.LastIndex(name, "::"); i > 0 && i+2 < len(name) {
		return name[:i], name[i+2:], true
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 && i+1 < len(name) {
		return name[:i], name[i+1:], true
	}
	return "", "", false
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
	if lang == "go" && recv.Name == "new" && len(recv.Args) == 1 && recv.Args[0] != nil {
		return stripTypeGenerics(recv.Args[0].Raw)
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
	// 2b. Explicit type import (Java, Kotlin, PHP).
	callerMod := p.files[caller.Path]
	if fqcn := callerMod.typeImports[rawType]; fqcn != "" {
		if idx := strings.LastIndexAny(fqcn, ".\\"); idx > 0 {
			pkg, sym := fqcn[:idx], fqcn[idx+1:]
			if f, ok := p.typesByPkg[caller.lang+"\x00"+pkg+"\x00"+sym]; ok && f != "" {
				return f, p.fileScope(f), sym
			}
		}
	}
	// 3. Same scope or same package/namespace.
	if caller.scope != "" {
		if f, ok := p.types[caller.scope+"\x00"+rawType]; ok {
			if f == "" {
				return "", "", ""
			}
			return f, caller.scope, rawType
		}
	}
	if callerMod.pkg != "" {
		if f, ok := p.typesByPkg[caller.lang+"\x00"+callerMod.pkg+"\x00"+rawType]; ok {
			if f == "" {
				return "", "", ""
			}
			return f, p.fileScope(f), rawType
		}
	}
	// 4. Short name fallback: same file, same scope, same package, or unique tracked type in language.
	short := rawType
	if idx := strings.LastIndexAny(rawType, ".\\:"); idx >= 0 {
		short = rawType[idx+1:]
	}
	if short != rawType {
		if f, ok := p.types[caller.Path+"\x00"+short]; ok && f != "" {
			return f, caller.scope, short
		}
		if caller.scope != "" {
			if f, ok := p.types[caller.scope+"\x00"+short]; ok && f != "" {
				return f, caller.scope, short
			}
		}
	}
	if f, ok := p.typesByLang[caller.lang+"\x00"+short]; ok && f != "" {
		return f, p.fileScope(f), short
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

// callConfinement classifies call shapes and confines receiver-scoped state
// mutations on locally constructed production receivers.
type callConfinement struct {
	f *frame
}

func (cc callConfinement) callShape(v *Value, x term, discarded bool) *CallShape {
	f := cc.f
	shape := &CallShape{
		Result: "used",
	}
	if discarded {
		shape.Result = "discarded"
	}
	if v == nil {
		shape.Receiver = "none"
		return shape
	}
	if v.Origin != nil {
		shape.TargetResolved = v.Origin.Target != ""
		shape.CalleeTracked = v.Origin.Production || v.Origin.Summary != nil
	}
	recvName := x.receiver
	if recvName == "" {
		if i := strings.Index(v.Name, "->"); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.IndexByte(v.Name, '.'); i > 0 {
			recvName = v.Name[:i]
		} else if i := strings.Index(v.Name, "::"); i > 0 {
			recvName = v.Name[:i]
		}
	}
	if recvName == "" {
		shape.Receiver = "none"
		return shape
	}
	if rv := f.vars[recvName]; rv != nil {
		switch {
		case slices.Contains(f.test.Parameters, rv):
			shape.Receiver = "parameter"
		case rv.Kind == "collection" || rv.Kind == "object" || rv.Kind == "literal" ||
			(rv.Kind == "op" && rv.Name == "&") ||
			strings.HasPrefix(rv.Name, "new ") ||
			strings.HasSuffix(rv.Name, ".new") ||
			strings.HasSuffix(rv.Name, "::new") ||
			(rv.Origin != nil && (!rv.Origin.Unknown || rv.Origin.Production)):
			shape.Receiver = "local"
			if !shape.CalleeTracked && cc.receiverTypeTracked(rv) {
				shape.CalleeTracked = true
			}
		case rv.Kind == "call" && cc.receiverTypeTracked(rv):
			shape.Receiver = "local"
			shape.CalleeTracked = true
		default:
			shape.Receiver = "fixture"
		}
		return shape
	}
	if recvName == "self" || recvName == "this" {
		shape.Receiver = "fixture"
		return shape
	}
	if slices.Contains(f.u.params, recvName) {
		shape.Receiver = "parameter"
		return shape
	}
	shape.Receiver = "module"
	if !shape.CalleeTracked && f.p.resolve(f.u, recvName) != nil {
		shape.CalleeTracked = true
	}
	return shape
}

// confineReceiverStateChange records a resolved discarded production call on a
// locally constructed receiver as a receiver-scoped write effect instead of a
// declaration-wide unknown (RC05, D7/D8).
func (cc callConfinement) confineReceiverStateChange(e event, v *Value) bool {
	f := cc.f
	if f.caller != nil || v == nil {
		return false
	}
	targetVal := v
	if (targetVal.Name == ".unwrap" || targetVal.Name == ".expect") && len(targetVal.Args) >= 1 && targetVal.Args[0] != nil {
		targetVal = targetVal.Args[0]
	}
	if targetVal.Origin == nil || targetVal.Origin.Target == "" || !targetVal.Origin.Production {
		return false
	}
	// A method that receives the testing handle can fail the test.
	if slices.ContainsFunc(targetVal.Origin.Arguments, (*Value).IsTestingHandle) {
		return false
	}
	alias, _, ok := splitMemberCall(targetVal.Name)
	if !ok || alias == "" || f.invalid[alias] || f.reassigned[alias] {
		return false
	}
	rv := f.vars[alias]
	if rv == nil || rv.Unknown || rv.Killed || f.mocks[rv] != nil || slices.Contains(f.test.Parameters, rv) {
		return false
	}
	ctor := constructedTypeName(f.u.lang, rv)
	if ctor == "" {
		return false
	}
	// Record the write effect on the receiver and on any locally constructed
	// mutable argument passed to the call.
	targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: rv})
	for _, arg := range targetVal.Origin.Arguments {
		if arg != nil && !literal(arg) && arg != rv && constructedTypeName(f.u.lang, arg) != "" {
			targetVal.Origin.Effects = append(targetVal.Origin.Effects, &Effect{Span: e.at, Kind: "write", Subject: arg})
		}
	}
	// Advance the receiver binding while preserving its constructed type so
	// subsequent method calls still resolve and depend on this production write.
	next := f.add(&Value{
		Span:        e.at,
		Kind:        rv.Kind,
		Name:        rv.Name,
		Raw:         rv.Raw,
		Constructed: ctor,
		Origin:      targetVal.Origin,
		Deps:        []*Value{rv, targetVal},
	})
	f.vars[alias] = next
	clear(f.mocks)
	f.state++
	return true
}

func (cc callConfinement) receiverTypeTracked(rv *Value) bool {
	f := cc.f
	if rv == nil {
		return false
	}
	if rv.Origin != nil && (rv.Origin.Production || rv.Origin.Summary != nil) {
		return true
	}
	name := strings.TrimPrefix(rv.Name, "new ")
	name = strings.TrimSuffix(name, ".new")
	name = strings.TrimSuffix(name, "::new")
	name = strings.TrimPrefix(name, "&")
	name = strings.TrimSuffix(name, "{}")
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if f.p.resolve(f.u, name) != nil {
		return true
	}
	for _, u := range f.p.defs {
		if u != nil && (strings.HasPrefix(u.name, name+".") || strings.HasPrefix(u.name, name+"::") || strings.HasPrefix(u.name, "(*"+name+").") || strings.HasPrefix(u.name, "("+name+").")) {
			return true
		}
	}
	return false
}

// discardedCall returns the operands of a call whose result is unused: the
// call itself, and its receiver when that is an expression.
func discardedCall(s source, call *node) []term {
	args := []term{s.term(call, 0)}
	if recv, ok := receiverTerm(s, call); ok {
		args = append(args, recv)
	}
	return args
}

// receiverTerm describes the receiver of a call when it is the result of
// another call, as in assertThat(result).isNotNull(). The outer call reaches
// every value that the inner calls were given. A receiver built from literals
// and modules, such as a schema, holds no value under test.
func receiverTerm(s source, call *node) (term, bool) {
	recv := callReceiverNode(call)
	if recv == nil {
		return term{}, false
	}
	t := term{at: s.span(recv), kind: "receiver", raw: s.text(recv)}
	calls := false
	var walk func(n *node, given bool)
	walk = func(n *node, given bool) {
		switch kind(n) {
		case "identifier", "simple_identifier", "variable_name", "instance_variable":
			t.args = append(t.args, term{at: s.span(n), kind: "id", raw: s.text(n)})
			return
		case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression",
			"member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
			calls = true
			if given {
				t.args = append(t.args, s.term(n, 0))
			}
		case "arguments", "argument_list", "value_arguments":
			given = true
		}
		for _, c := range children(n) {
			walk(c, given)
		}
	}
	walk(recv, false)
	return t, calls && len(t.args) > 0
}

func callReceiverNode(call *node) *node {
	switch kind(call) {
	case "call", "call_expression", "method_invocation", "invocation_expression", "member_call_expression", "nullsafe_member_call_expression":
	default:
		return nil
	}
	if recv := firstNode(field(call, "object"), field(call, "receiver")); recv != nil {
		return recv
	}
	callee := field(call, "function")
	if callee == nil {
		callee = call.NamedChild(0)
	}
	switch kind(callee) {
	case "member_expression", "attribute", "field_expression", "selector_expression", "member_access_expression", "navigation_expression":
		return callee.NamedChild(0)
	}
	return nil
}

// receiverReach returns the values that a discarded call can touch through a
// receiver described by receiverTerm.
func (cc callConfinement) receiverReach(recv term) []*Value {
	f := cc.f
	var touched []*Value
	project := false
	for _, arg := range recv.args {
		if arg.kind == "call" {
			project = project || f.p.resolve(f.u, arg.name) != nil
		} else if v := f.vars[arg.raw]; v != nil {
			touched = append(touched, v)
		}
	}
	if project {
		return []*Value{f.add(&Value{Span: recv.at, Kind: "receiver", Raw: recv.raw, Deps: touched})}
	}
	return touched
}
