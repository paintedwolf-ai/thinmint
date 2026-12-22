package graph

import (
	"path"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// A forwarding rule passes a single arm's expr operands in order.
// No token expansion, external resolution or generated code is involved.
type rustForward struct {
	target   string
	arity    int
	end      uint
	file     string
	exported bool
}

func (s source) rustWrappers(root *node) map[string]rustForward {
	out := map[string]rustForward{}
	traverse(root, func(n *node) bool {
		if kind(n) != "macro_definition" {
			return true
		}
		name := s.text(field(n, "name"))
		exported := strings.Contains(s.preceding(n), "#[macro_export]")
		topLevel := n.Parent().Id() == root.Id()
		if !topLevel && !exported {
			return false
		}
		if _, ok := out[name]; ok || n.HasError() || n.NamedChildCount() != 2 || n.EndByte()-n.StartByte() > 4096 {
			out[name] = rustForward{}
			return false
		}
		f := s.rustArm(n)
		if f.target != "" {
			f.file = s.path
			f.exported = exported
		}
		out[name] = f
		return false
	})
	return out
}

func (s source) rustArm(n *node) rustForward {
	rule := n.NamedChild(1)
	lhs, rhs := field(rule, "left"), field(rule, "right")
	if kind(lhs) != "token_tree_pattern" || kind(rhs) != "token_tree" || rhs.NamedChildCount() != 2 || (rhs.ChildCount() != 5 && rhs.ChildCount() != 6) || s.text(rhs.Child(2)) != "!" || (rhs.ChildCount() == 6 && s.text(rhs.Child(4)) != ";") {
		return rustForward{}
	}
	call := rhs.NamedChild(1)
	if kind(call) != "token_tree" || call.NamedChildCount() != lhs.NamedChildCount() {
		return rustForward{}
	}
	count := lhs.NamedChildCount()
	target := s.text(rhs.NamedChild(0))
	_, _, entry, ok := s.fw.Name("rs", fw.Macro, "std", target)
	if !ok {
		return rustForward{}
	}
	need := 0
	for i, r := range entry.Roles {
		if r == fw.Actual || r == fw.Expected {
			need = i + 1
		}
	}
	if int(count) < need {
		return rustForward{}
	}
	if count > 16 || lhs.ChildCount() != 2*count+1 || call.ChildCount() != 2*count+1 {
		return rustForward{}
	}
	slots := map[string]int{}
	for i := uint(0); i < count; i++ {
		a := lhs.NamedChild(i)
		if i > 0 && (s.text(lhs.Child(2*i)) != "," || s.text(call.Child(2*i)) != ",") {
			return rustForward{}
		}
		key := s.text(field(a, "name"))
		if kind(a) != "token_binding_pattern" || key == "" || s.text(field(a, "type")) != "expr" {
			return rustForward{}
		}
		if _, ok := slots[key]; ok {
			return rustForward{}
		}
		slots[key] = int(i)
	}
	f := rustForward{target: target, end: n.EndByte()}
	for i := uint(0); i < count; i++ {
		v := call.NamedChild(i)
		key := s.text(v)
		j, ok := slots[key]
		// Reordering effectful operands changes evaluation order.
		if !ok || kind(v) != "metavariable" || j != int(i) {
			return rustForward{}
		}
		f.arity++
		delete(slots, key)
	}
	return f
}

type rustUseScope struct {
	exact     map[string]string
	wildcards []string
	mods      map[string]bool
	superGlob bool
}

func (s source) collectRustUses(container *node) rustUseScope {
	sc := rustUseScope{exact: map[string]string{}, mods: map[string]bool{}}
	put := func(local, full string) {
		if local == "" || full == "" {
			return
		}
		if prev, exists := sc.exact[local]; exists && prev != full {
			sc.exact[local] = ""
			return
		}
		sc.exact[local] = full
	}
	var walkUse func(prefix string, n *node)
	walkUse = func(prefix string, n *node) {
		if n == nil {
			return
		}
		join := func(a, b string) string {
			b = strings.TrimPrefix(b, "::")
			if a == "" {
				return b
			}
			if b == "" {
				return a
			}
			return a + "::" + b
		}
		switch kind(n) {
		case "identifier":
			name := s.text(n)
			put(name, join(prefix, name))
		case "self":
			if prefix != "" {
				parts := strings.Split(prefix, "::")
				put(parts[len(parts)-1], prefix)
			}
		case "scoped_identifier":
			full := join(prefix, s.text(n))
			name := s.text(field(n, "name"))
			put(name, full)
		case "use_as_clause":
			alias := s.text(field(n, "alias"))
			path := s.text(field(n, "path"))
			put(alias, join(prefix, path))
		case "scoped_use_list":
			base := join(prefix, s.text(field(n, "path")))
			if list := field(n, "list"); list != nil {
				for _, item := range children(list) {
					walkUse(base, item)
				}
			}
		case "use_list":
			for _, item := range children(n) {
				walkUse(prefix, item)
			}
		case "use_wildcard":
			raw := strings.TrimPrefix(s.text(n), "::")
			base := strings.TrimSuffix(raw, "::*")
			if base == raw {
				return
			}
			full := join(prefix, base)
			if full == "super" {
				sc.superGlob = true
			} else if full != "" {
				sc.wildcards = append(sc.wildcards, full)
			}
		}
	}
	for _, c := range children(container) {
		switch kind(c) {
		case "use_declaration":
			walkUse("", field(c, "argument"))
		case "mod_item":
			if name := s.text(field(c, "name")); name != "" {
				sc.mods[name] = true
			}
		}
	}
	return sc
}

func rustHasLocalMacroDef(container *node, name string, beforeByte uint, textOf func(*node) string) bool {
	for _, c := range children(container) {
		if kind(c) == "macro_definition" && c.EndByte() <= beforeByte && textOf(field(c, "name")) == name {
			return true
		}
	}
	return false
}

// rustMacroResolve resolves a macro invocation name against lexical Rust use
// imports and framework tables. When no framework table matches, crateLocal
// names the candidate crate-local macro_rules! definition, if any.
func (b *builder) rustMacroResolve(n *node, rawName string) (fw.Entry, string, bool) {
	absolute := strings.HasPrefix(rawName, "::")
	name := strings.TrimPrefix(rawName, "::")
	head, rest, hasSep := strings.Cut(name, "::")

	var scopes []rustUseScope
	for cur := n.Parent(); cur != nil; cur = cur.Parent() {
		switch kind(cur) {
		case "block", "source_file":
			if !absolute && !hasSep && rustHasLocalMacroDef(cur, name, n.StartByte(), b.text) {
				return fw.Entry{}, "", false
			}
			scopes = append(scopes, b.collectRustUses(cur))
		case "declaration_list":
			if kind(cur.Parent()) == "mod_item" {
				if !absolute && !hasSep && rustHasLocalMacroDef(cur, name, n.StartByte(), b.text) {
					return fw.Entry{}, "", false
				}
				sc := b.collectRustUses(cur)
				scopes = append(scopes, sc)
				if !sc.superGlob {
					cur = nil
				}
			}
		}
		if cur == nil {
			break
		}
	}

	if !absolute {
		for _, sc := range scopes {
			if target, bound := sc.exact[head]; bound {
				if target == "" {
					return fw.Entry{}, "", false
				}
				resolved := target
				if hasSep {
					resolved = target + "::" + rest
				}
				if leaf, ok := strings.CutPrefix(resolved, "crate::"); ok && !strings.Contains(leaf, "::") {
					return fw.Entry{}, leaf, false
				}
				if leaf, ok := strings.CutPrefix(resolved, "super::"); ok && !strings.Contains(leaf, "::") {
					return fw.Entry{}, leaf, false
				}
				if idx := strings.LastIndex(resolved, "::"); idx > 0 {
					modPath, macroName := resolved[:idx], resolved[idx+2:]
					if _, _, e, ok := b.fw.Name("rs", fw.Import, modPath, macroName); ok {
						return e, "", true
					}
				}
				return fw.Entry{}, "", false
			}
		}
	}

	if hasSep {
		if !absolute && head == "crate" && !strings.Contains(rest, "::") {
			return fw.Entry{}, rest, false
		}
		if !absolute {
			for _, sc := range scopes {
				if sc.mods[head] {
					return fw.Entry{}, "", false
				}
			}
		}
		if idx := strings.LastIndex(name, "::"); idx > 0 {
			modPath, macroName := name[:idx], name[idx+2:]
			if _, _, e, ok := b.fw.Name("rs", fw.Qualifier, modPath, macroName); ok {
				return e, "", true
			}
		}
		return fw.Entry{}, "", false
	}

	if !absolute {
		var found fw.Entry
		hits := 0
		for _, sc := range scopes {
			for _, w := range sc.wildcards {
				if _, _, e, ok := b.fw.Name("rs", fw.Import, w, name); ok {
					found = e
					hits++
				}
			}
		}
		if hits == 1 {
			return found, "", true
		}
		if hits > 1 {
			return fw.Entry{}, "", false
		}
	}

	if !absolute {
		if _, _, e, ok := b.fw.Name("rs", fw.Macro, "std", name); ok {
			return e, "", true
		}
		return fw.Entry{}, name, false
	}
	return fw.Entry{}, "", false
}

func (s source) variantPattern(args []*node) (event, bool) {
	if len(args) < 2 {
		return event{}, false
	}
	if kind(args[1]) == "identifier" && s.text(args[1]) == "None" {
		return event{op: "check", name: "variant", variant: "None", args: []term{s.term(args[0], 0)}}, true
	}
	if kind(args[1]) != "call_expression" {
		return event{}, false
	}
	variant := s.text(field(args[1], "function"))
	switch variant {
	case "Ok", "Err", "Some":
	default:
		return event{}, false
	}
	pat := children(field(args[1], "arguments"))
	if len(pat) != 1 {
		return event{}, false
	}
	out := event{op: "check", name: "variant", variant: variant, args: []term{s.term(args[0], 0)}}
	if s.text(pat[0]) != "_" {
		v := s.term(pat[0], 0)
		switch v.kind {
		case "number", "text", "bool":
			out.args = append(out.args, v)
		default:
			return event{}, false
		}
	}
	return out, true
}

func (s source) variantCheck(args []*node) (event, bool) {
	if len(args) == 0 || kind(args[0]) != "macro_invocation" || s.text(field(args[0], "macro")) != "matches" {
		return event{}, false
	}
	n := args[0]
	raw := s.text(n.NamedChild(n.NamedChildCount() - 1))
	if len(raw) < 3 {
		return event{}, false
	}
	sub := source{lang: s.lang, adapter: s.adapter, path: s.path, fw: s.fw, data: []byte("fn thinmint(){observe(" + raw[1:len(raw)-1] + ");}")}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(sub)
	if err != nil {
		return event{}, false
	}
	defer tree.Close()
	if tree.RootNode().HasError() {
		return event{}, false
	}
	var out event
	traverse(tree.RootNode(), func(n *node) bool {
		if kind(n) != "call_expression" {
			return true
		}
		if c, ok := sub.variantPattern(children(field(n, "arguments"))); ok {
			out = c
		}
		return false
	})
	return out, out.name != ""
}

func (p *program) crateRoot(file string) string {
	dir := path.Dir(file)
	for {
		manifest := path.Join(dir, "Cargo.toml")
		if m, ok := p.files[manifest]; ok && m.crateRoot {
			return dir
		}
		parent := path.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}

func (p *program) rustMacro(file, name string) (rustForward, bool) {
	bucket := p.rustMacros[p.crateRoot(file)]
	if bucket == nil {
		return rustForward{}, false
	}
	f, ok := bucket[name]
	return f, ok && f.target != ""
}

func (f *frame) rustForwardMacro(e event) (handled, stop bool) {
	w, ok := f.p.rustMacro(f.u.Path, e.name)
	if !ok || len(e.args[0].args) != w.arity || (w.file == f.u.Path && !w.exported) {
		return false, false
	}
	_, _, entry, ok := f.p.fw.Name("rs", fw.Macro, "std", w.target)
	if !ok {
		return false, false
	}
	if w.file != "" && w.file != f.u.Path && !slices.Contains(f.test.Dependencies, w.file) {
		f.test.Dependencies = append(f.test.Dependencies, w.file)
	}
	args := e.args[0].args
	switch entry.Effect {
	case fw.Output:
		for _, arg := range args {
			f.resolve(arg)
		}
		return true, false
	case fw.Failure:
		op := "nonfatal"
		if entry.Fatal {
			op = "throw"
		}
		f.steps = append(f.steps, instruction{op: op, at: e.at})
		return true, entry.Fatal
	case fw.Check:
		c := event{at: e.at, op: "check", name: "condition", expr: e.expr}
		switch entry.Kind {
		case "predicate":
			if len(args) > 0 {
				c = predicateTerm(args[0], entry.Negate)
				c.at = e.at
				c.expr = e.expr
			}
		case "equal", "not_equal":
			var actual, expected term
			haveActual, haveExpected := false, false
			for i, r := range entry.Roles {
				if i >= len(args) {
					continue
				}
				switch r {
				case fw.Actual:
					actual, haveActual = args[i], true
				case fw.Expected:
					expected, haveExpected = args[i], true
				}
			}
			if haveActual && haveExpected {
				c.name = entry.Kind
				c.args = []term{actual, expected}
				if c.name == "not_equal" {
					c.nullExclusion()
				}
			}
		default:
			if len(args) > 0 {
				c.args = args[:1]
			}
		}
		(checkRecorder{f}).check(c)
		return true, false
	}
	return false, false
}

func predicateTerm(t term, neg bool) event {
	plain := event{op: "check", name: "condition", args: []term{t}}
	for t.kind == "expression" && t.name == "!" && len(t.args) == 1 {
		neg = !neg
		t = t.args[0]
	}
	switch t.kind {
	case "expression":
		if len(t.args) == 2 {
			switch t.name {
			case "<", ">", "<=", ">=":
				plain.name = map[string]string{"<": "lt", ">": "gt", "<=": "le", ">=": "ge"}[t.name]
				if neg {
					plain.name = map[string]string{"lt": "ge", "le": "gt", "ge": "lt", "gt": "le"}[plain.name]
				}
				plain.args = t.args
			case "==", "!=":
				negative := (t.name == "!=") != neg
				plain.name = "equal"
				if negative {
					plain.name = "not_equal"
				}
				plain.args = t.args
				if negative {
					plain.nullExclusion()
				}
			}
		}
	case "bool":
		plain.name = "constant"
		if neg {
			plain.variant = "negated"
		}
		plain.args = []term{t}
	case "call":
		plain.args = []term{t}
		if neg {
			plain.name = "falsy"
		} else {
			plain.name = "truthy"
		}
		switch t.name {
		case ".contains":
			if len(t.args) == 2 {
				plain.name = "contains"
				if neg {
					plain.name = "excludes"
				}
				plain.args = t.args
			}
		case ".is_err", ".is_ok", ".is_some", ".is_none":
			if len(t.args) == 1 {
				plain.name = "variant"
				plain.variant = map[string]string{".is_some": "Some", ".is_none": "None", ".is_ok": "Ok", ".is_err": "Err"}[t.name]
				if neg {
					plain.variant = map[string]string{"Some": "None", "None": "Some", "Ok": "Err", "Err": "Ok"}[plain.variant]
				}
				plain.args = t.args
			}
		}
	case "id", "member":
		plain.args = []term{t}
		if neg {
			plain.name = "falsy"
		} else {
			plain.name = "truthy"
		}
	}
	return plain
}

func (b *builder) rustMatch(u *unit, n *node, depth int) ([]event, bool) {
	val, body := field(n, "value"), field(n, "body")
	if val == nil || body == nil || kind(body) != "match_block" {
		return nil, false
	}
	var arms []*node
	for _, c := range children(body) {
		if kind(c) != "match_arm" {
			return nil, false
		}
		arms = append(arms, c)
	}
	if len(arms) == 0 || len(arms) > 16 {
		return nil, false
	}
	var preamble []event
	var scrutinee term
	if kind(val) == "identifier" {
		scrutinee = b.term(val, 0)
	} else {
		name := "$match_" + strconv.Itoa(int(n.StartByte()))
		preamble = []event{{at: b.span(val), op: "bind", declare: true, names: []string{name}, args: []term{b.term(val, 0)}}}
		scrutinee = term{at: b.span(val), kind: "id", raw: name}
	}
	armBodies := make([][]event, len(arms))
	for i, arm := range arms {
		pat, armBody := field(arm, "pattern"), field(arm, "value")
		if pat == nil || armBody == nil {
			return nil, false
		}
		bindName, ok := b.rustMatchPattern(pat)
		if !ok {
			return nil, false
		}
		var bodyEvents []event
		switch kind(armBody) {
		case "unit_expression":
		case "block", "macro_invocation", "call_expression", "return_expression", "break_expression", "continue_expression", "if_expression", "for_expression", "while_expression", "assignment_expression", "match_expression":
			bodyEvents = b.block(u, armBody, depth+1)
		default:
			return nil, false
		}
		if bindName != "" {
			bind := event{at: b.span(pat), op: "bind", declare: true, names: []string{bindName}, args: []term{scrutinee}}
			bodyEvents = append([]event{bind}, bodyEvents...)
		}
		armBodies[i] = bodyEvents
	}
	if len(arms) == 1 {
		return append(preamble, armBodies[0]...), true
	}
	chain := armBodies[len(arms)-1]
	for i := len(arms) - 2; i >= 0; i-- {
		guard := term{at: b.span(arms[i]), kind: "expression", name: "match", raw: b.text(field(arms[i], "pattern")), args: []term{scrutinee}}
		chain = []event{{at: b.span(arms[i]), op: "if", args: []term{guard}, body: armBodies[i], other: chain}}
	}
	return append(preamble, chain...), true
}

func (b *builder) rustMatchPattern(pat *node) (string, bool) {
	if field(pat, "condition") != nil || pat.NamedChildCount() > 1 {
		return "", false
	}
	if pat.NamedChildCount() == 0 {
		return "", strings.TrimSpace(b.text(pat)) == "_"
	}
	p := pat.NamedChild(0)
	switch kind(p) {
	case "_":
		return "", true
	case "identifier":
		name := b.text(p)
		if name == "_" || name == "None" {
			return "", true
		}
		if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
			return name, true
		}
		return "", true
	case "scoped_identifier", "integer_literal", "string_literal", "raw_string_literal", "char_literal", "boolean_literal", "negative_literal":
		return "", true
	case "tuple_struct_pattern":
		parts := children(p)
		if len(parts) == 1 && p.ChildCount() == 4 && b.text(p.Child(2)) == "_" {
			return "", true
		}
		if len(parts) != 2 {
			return "", false
		}
		inner := parts[1]
		switch kind(inner) {
		case "_":
			return "", true
		case "identifier":
			name := b.text(inner)
			if name == "_" {
				return "", true
			}
			return name, true
		case "mut_pattern":
			if inner.NamedChildCount() == 1 && kind(inner.NamedChild(0)) == "identifier" {
				return b.text(inner.NamedChild(0)), true
			}
			return "", false
		case "integer_literal", "string_literal", "raw_string_literal", "char_literal", "boolean_literal", "negative_literal":
			return "", true
		}
	}
	return "", false
}
