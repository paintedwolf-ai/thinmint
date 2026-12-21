package graph

import (
	"fmt"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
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

// goTestingParam returns the name and parameter index of the unique
// *testing.T, *testing.B or testing.TB parameter, or ("", -1) if none or ambiguous.
func (s source) goTestingParam(n *node) (string, int) {
	if s.lang != "go" || n == nil {
		return "", -1
	}
	p := field(n, "parameters")
	if p == nil {
		return "", -1
	}
	foundName, foundIdx := "", -1
	idx := 0
	for i := uint(0); i < p.NamedChildCount(); i++ {
		a := p.NamedChild(i)
		typ := s.text(field(a, "type"))
		isHandle := typ == "*testing.T" || typ == "*testing.B" || typ == "testing.TB"
		names := uint(0)
		for j := uint(0); j+1 < a.NamedChildCount(); j++ {
			nameNode := a.NamedChild(j)
			if isHandle {
				name := s.text(nameNode)
				if kind(nameNode) != "identifier" || name == "" || foundIdx >= 0 {
					return "", -1
				}
				foundIdx = idx
				if name != "_" {
					foundName = name
				}
			}
			idx++
			names++
		}
		if names == 0 {
			if isHandle {
				return "", -1
			}
			idx++
		}
	}
	return foundName, foundIdx
}

func (s source) testingHelper(n *node) bool {
	if kind(n) != "function_declaration" || field(n, "result") != nil {
		return false
	}
	_, idx := s.goTestingParam(n)
	return idx >= 0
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
	if !token.IsExported(symbol) || !compiler && (f.vars[alias] != nil || slices.Contains(f.u.params, alias)) {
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
	if candidate == nil || candidate.loss != nil || TestFile(candidate.Path) {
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

// Recognize a testing helper by its failure path, independent of its name.
// A successful early return must be followed only by failure diagnostics
// and an unconditional failure on the active handle.
func (b *builder) guardHelper(u *unit, decl, body *node) (event, bool) {
	if !u.helper {
		return event{}, false
	}
	block := func(n *node) []*node {
		a := children(n)
		if len(a) == 1 && kind(a[0]) == "statement_list" {
			return children(a[0])
		}
		return a
	}
	callee := func(x *node) string {
		if kind(x) != "expression_statement" || x.NamedChildCount() != 1 {
			return ""
		}
		return b.text(field(x.NamedChild(0), "function"))
	}
	a := block(body)
	if len(a) > 0 {
		if entry, ok := b.named(u, callee(a[0])); ok && entry.Effect == fw.None {
			a = a[1:]
		}
	}
	if len(a) == 0 || kind(a[0]) != "if_statement" || field(a[0], "initializer") != nil || field(a[0], "alternative") != nil {
		return event{}, false
	}
	branch := block(field(a[0], "consequence"))
	if len(branch) != 1 {
		return event{}, false
	}
	neg := len(a) == 1
	if neg {
		if callee(branch[0]) != "panic" || b.shadow["panic"] {
			return event{}, false
		}
	} else {
		if kind(branch[0]) != "return_statement" || len(a) > 3 {
			return event{}, false
		}
		if len(a) == 3 {
			if kind(a[1]) != "short_var_declaration" {
				return event{}, false
			}
			vars := unpack(field(a[1], "left"))
			if len(vars) != 1 || b.text(vars[0]) == u.handle() {
				return event{}, false
			}
		}
		if entry, ok := b.named(u, callee(a[len(a)-1])); !ok || entry.Effect != fw.Failure || !entry.Fatal {
			return event{}, false
		}
	}
	cond := field(a[0], "condition")
	params := children(field(decl, "parameters"))
	if len(params) > 1 && kind(params[len(params)-1]) == "variadic_parameter_declaration" {
		last := b.text(field(params[len(params)-1], "name"))
		used := false
		traverse(cond, func(n *node) bool {
			if kind(n) == "identifier" && b.text(n) == last {
				used = true
			}
			return !used
		})
		if used || len(u.params) < 2 || u.params[len(u.params)-1] != last {
			return event{}, false
		}
		u.params = u.params[:len(u.params)-1]
		u.trailingMessages = true
		u.variadic = false
	}
	check := b.predicate(cond, neg)
	check.at = b.span(cond)
	check.expr = b.text(cond)
	if neg {
		check.names = []string{"panic"}
	}
	return check, true
}

// goSwitchLowerer lowers a Go expression switch without fallthrough or
// switch-level break into chained if/else events, placing default last.
type goSwitchLowerer struct {
	b *builder
}

func (gl goSwitchLowerer) lower(u *unit, n *node, depth int) []event {
	b := gl.b
	unsupported := false
	for _, c := range children(n) {
		if kind(c) != "expression_case" && kind(c) != "default_case" {
			continue
		}
		traverse(c, func(x *node) bool {
			switch kind(x) {
			case "fallthrough_statement", "break_statement":
				unsupported = true
				return false
			case "for_statement", "expression_switch_statement", "type_switch_statement", "select_statement", "func_literal":
				return false
			}
			return !unsupported
		})
		if unsupported {
			return []event{{at: b.span(n), op: "unknown", name: "unsupported control: expression_switch_statement"}}
		}
	}
	sub := func(x *node) []event { return b.block(u, x, depth+1) }
	var events []event
	if init := field(n, "initializer"); init != nil {
		events = append(events, sub(init)...)
	}
	val := field(n, "value")
	var scrutinee term
	if val != nil {
		if kind(val) == "identifier" {
			scrutinee = b.term(val, 0)
		} else {
			tmp := fmt.Sprintf("\x00switch%d", depth)
			events = append(events, event{at: b.span(val), op: "bind", declare: true, names: []string{tmp}, args: []term{b.term(val, 0)}})
			scrutinee = term{at: b.span(val), kind: "id", raw: tmp}
		}
	}
	type switchArm struct {
		at    Span
		guard term
		body  []event
	}
	var arms []switchArm
	var defaultBody []event
	caseBody := func(c *node) []event {
		for _, ch := range children(c) {
			if kind(ch) == "statement_list" {
				return sub(ch)
			}
		}
		return nil
	}
	for _, c := range children(n) {
		switch kind(c) {
		case "default_case":
			defaultBody = caseBody(c)
		case "expression_case":
			vals := unpack(field(c, "value"))
			if len(vals) == 0 {
				return []event{{at: b.span(n), op: "unknown", name: "unsupported control: expression_switch_statement"}}
			}
			var guard term
			for i, cv := range vals {
				var cond term
				if val == nil {
					cond = b.term(cv, 0)
				} else {
					rhs := b.term(cv, 0)
					cond = term{at: b.span(cv), kind: "expression", name: "==", args: []term{scrutinee, rhs}, raw: scrutinee.raw + " == " + rhs.raw}
				}
				if i == 0 {
					guard = cond
				} else {
					guard = term{at: b.span(c), kind: "expression", name: "||", args: []term{guard, cond}, raw: guard.raw + " || " + cond.raw}
				}
			}
			arms = append(arms, switchArm{at: b.span(c), guard: guard, body: caseBody(c)})
		}
	}
	tail := defaultBody
	for i := len(arms) - 1; i >= 0; i-- {
		tail = []event{{at: arms[i].at, op: "if", args: []term{arms[i].guard}, body: arms[i].body, other: tail}}
	}
	return append(events, tail...)
}

func hasAnyCheckEvent(events []event) bool {
	for _, e := range events {
		if e.op == "check" || hasAnyCheckEvent(e.body) || hasAnyCheckEvent(e.other) || hasAnyCheckEvent(e.cleanup) {
			return true
		}
	}
	return false
}

func lowerGoStatement(b *builder, n *node, sub func(*node) []event) ([]event, bool) {
	if b.goSync == nil {
		return nil, false
	}
	return settlement.LowerGoStatement(b.goSync, n, func(stmt *node) ([]event, bool) {
		lowered := sub(stmt)
		return lowered, hasAnyCheckEvent(lowered)
	}, func(body []event, keys []string, unknown bool) event {
		return event{
			op:             "region",
			expr:           "detached",
			variant:        "goroutine",
			at:             b.span(n),
			body:           body,
			settleKeys:     keys,
			settledUnknown: unknown,
		}
	})
}

func enterSettlementScopes(b *builder, n *node, depth int) func() {
	var savedGoSync settlement.GoSyncBlockScope
	if b.goSync != nil && kind(n) == "block" && depth > 0 {
		savedGoSync = b.goSync.EnterBlock()
	}
	var savedWebProm settlement.WebPromiseScope
	if b.webPromises != nil && kind(n) == "statement_block" && depth > 0 {
		savedWebProm = b.webPromises.EnterBlock()
	}
	return func() {
		if savedGoSync.Active {
			b.goSync.LeaveBlock(savedGoSync)
		}
		if savedWebProm.Active {
			b.webPromises.LeaveBlock(savedWebProm)
		}
	}
}
