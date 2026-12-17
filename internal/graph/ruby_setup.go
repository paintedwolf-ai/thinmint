package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type rubyClassInfo struct {
	node             *node
	name             string
	superclass       string
	methods          map[string]bool
	hasMethodMissing bool
	hasMixin         bool
	setup            *node
	teardown         *node
}

type rubyClassIndex struct {
	byID   map[uintptr]*rubyClassInfo
	byName map[string]*rubyClassInfo
}

type rubyLetDef struct {
	name      string
	node      *node
	body      *node
	eager     bool
	isSubject bool
}

type rubySuiteInfo struct {
	node             *node
	kindName         string // describe, context, shared_examples, etc.
	skipped          bool
	shared           bool
	hasSharedInclude bool
	hasMixin         bool
	hasAround        bool
	hasMethodMissing bool
	before           []*node
	after            []*node
	lets             []rubyLetDef
	methods          map[string]bool
	constLiterals    map[string]*node
}

type rubySuiteIndex struct {
	byID map[uintptr]*rubySuiteInfo
}

func rubyBlockBody(call *node) *node {
	blk := field(call, "block")
	if blk == nil {
		return nil
	}
	return field(blk, "body")
}

func rubyBlockParams(s source, call *node) []string {
	blk := field(call, "block")
	if blk == nil {
		return nil
	}
	params := field(blk, "parameters")
	if params == nil {
		return nil
	}
	var out []string
	for _, c := range children(params) {
		switch kind(c) {
		case "identifier":
			out = append(out, s.text(c))
		default:
			if name := field(c, "name"); name != nil {
				out = append(out, s.text(name))
			} else if c.NamedChildCount() > 0 {
				out = append(out, s.text(c.NamedChild(0)))
			}
		}
	}
	return out
}

func rubyMethodParams(s source, n *node) []string {
	if kind(n) == "call" {
		return rubyBlockParams(s, n)
	}
	p := field(n, "parameters")
	if p == nil {
		return nil
	}
	var out []string
	for _, c := range children(p) {
		switch kind(c) {
		case "identifier":
			out = append(out, s.text(c))
		case "optional_parameter", "splat_parameter", "hash_splat_parameter", "keyword_parameter", "block_parameter":
			if name := field(c, "name"); name != nil {
				out = append(out, s.text(name))
			}
		}
	}
	return out
}

func rubyEnclosingClass(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class" {
			return p
		}
	}
	return nil
}

func rubyQualifiedMethodName(s source, n *node) string {
	name := s.text(field(n, "name"))
	if name == "" {
		return ""
	}
	var parts []string
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class" || kind(p) == "module" {
			if cn := s.text(field(p, "name")); cn != "" {
				parts = append(parts, cn)
			}
		}
	}
	if len(parts) == 0 {
		return name
	}
	slices.Reverse(parts)
	parts = append(parts, name)
	return strings.Join(parts, "::")
}

func rubyIsSuiteCall(s source, n *node) (string, bool) {
	if kind(n) != "call" || field(n, "block") == nil {
		return "", false
	}
	recv := field(n, "receiver")
	if recv != nil && s.text(recv) != "RSpec" {
		return "", false
	}
	method := s.text(field(n, "method"))
	switch method {
	case "describe", "context", "feature", "xdescribe", "xcontext",
		"shared_examples", "shared_examples_for", "shared_context":
		return method, true
	}
	return "", false
}

func rubyIsExampleCall(s source, n *node) (name string, body *node, skipped bool, ok bool) {
	if kind(n) != "call" || field(n, "receiver") != nil {
		return "", nil, false, false
	}
	method := s.text(field(n, "method"))
	t, _, bound := s.fw.Bound("rb", fw.Global, "RSpec")
	if !bound {
		return "", nil, false, false
	}
	e, listed := t.Names[method]
	if !listed {
		return "", nil, false, false
	}
	if e.Registration != "test" && !(e.Registration == "skip" && (method == "xit" || method == "xspecify" || method == "xexample" || method == "xscenario")) {
		return "", nil, false, false
	}
	body = rubyBlockBody(n)
	if body == nil {
		return "", nil, false, false
	}
	title := method
	if args := children(field(n, "arguments")); len(args) > 0 {
		if raw := trim(s.text(args[0])); raw != "" {
			title = raw
		}
	}
	return title, body, e.Registration == "skip", true
}

func rubyIsSetupOrLetCall(s source, n *node) bool {
	if kind(n) != "call" || field(n, "receiver") != nil {
		return false
	}
	switch s.text(field(n, "method")) {
	case "before", "after", "around", "let", "let!", "subject", "subject!":
		return field(n, "block") != nil
	}
	return false
}

func (b *builder) rubyBuildIndexes(root *node) {
	clsIdx := &rubyClassIndex{
		byID:   map[uintptr]*rubyClassInfo{},
		byName: map[string]*rubyClassInfo{},
	}
	suiteIdx := &rubySuiteIndex{
		byID: map[uintptr]*rubySuiteInfo{},
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class":
			info := &rubyClassInfo{
				node:       n,
				name:       b.text(field(n, "name")),
				superclass: rubySuperclassName(b.source, field(n, "superclass")),
				methods:    map[string]bool{},
			}
			for _, stmt := range children(field(n, "body")) {
				switch kind(stmt) {
				case "method":
					mn := b.text(field(stmt, "name"))
					if mn != "" {
						info.methods[mn] = true
					}
					switch mn {
					case "setup":
						info.setup = stmt
					case "teardown":
						info.teardown = stmt
					case "method_missing":
						info.hasMethodMissing = true
					}
				case "call":
					if field(stmt, "receiver") == nil {
						m := b.text(field(stmt, "method"))
						if m == "include" || m == "prepend" || m == "extend" {
							info.hasMixin = true
						}
						if m == "define_method" {
							args := children(field(stmt, "arguments"))
							if len(args) >= 1 && trimRubySymbol(b.text(args[0])) == "method_missing" {
								info.hasMethodMissing = true
							}
						}
					}
				}
			}
			clsIdx.byID[n.Id()] = info
			if info.name != "" {
				if _, exists := clsIdx.byName[info.name]; exists {
					clsIdx.byName[info.name] = nil
				} else {
					clsIdx.byName[info.name] = info
				}
			}
		case "call":
			suiteKind, ok := rubyIsSuiteCall(b.source, n)
			if !ok {
				return true
			}
			info := &rubySuiteInfo{
				node:          n,
				kindName:      suiteKind,
				skipped:       suiteKind == "xdescribe" || suiteKind == "xcontext",
				shared:        suiteKind == "shared_examples" || suiteKind == "shared_examples_for" || suiteKind == "shared_context",
				methods:       map[string]bool{},
				constLiterals: map[string]*node{},
			}
			for _, stmt := range children(rubyBlockBody(n)) {
				switch kind(stmt) {
				case "method":
					mn := b.text(field(stmt, "name"))
					if mn != "" {
						info.methods[mn] = true
					}
					if mn == "method_missing" {
						info.hasMethodMissing = true
					}
				case "assignment":
					lhs, rhs := field(stmt, "left"), field(stmt, "right")
					if (kind(lhs) == "constant" || kind(lhs) == "identifier") && (kind(rhs) == "array" || kind(rhs) == "hash") {
						info.constLiterals[b.text(lhs)] = rhs
					}
				case "call":
					if field(stmt, "receiver") != nil {
						continue
					}
					m := b.text(field(stmt, "method"))
					args := children(field(stmt, "arguments"))
					body := rubyBlockBody(stmt)
					switch m {
					case "before":
						if body != nil {
							info.before = append(info.before, stmt)
						}
					case "after":
						if body != nil {
							info.after = append(info.after, stmt)
						}
					case "around":
						info.hasAround = true
					case "let", "let!":
						if body != nil && len(args) >= 1 {
							if lname := trimRubySymbol(b.text(args[0])); lname != "" {
								info.lets = append(info.lets, rubyLetDef{
									name:  lname,
									node:  stmt,
									body:  body,
									eager: m == "let!",
								})
							}
						}
					case "subject", "subject!":
						if body != nil {
							eager := m == "subject!"
							info.lets = append(info.lets, rubyLetDef{
								name:      "subject",
								node:      stmt,
								body:      body,
								eager:     eager,
								isSubject: true,
							})
							if len(args) >= 1 {
								if sname := trimRubySymbol(b.text(args[0])); sname != "" && sname != "subject" {
									info.lets = append(info.lets, rubyLetDef{
										name:      sname,
										node:      stmt,
										body:      body,
										eager:     eager,
										isSubject: true,
									})
								}
							}
						}
					case "it_behaves_like", "it_should_behave_like", "include_examples", "include_context":
						info.hasSharedInclude = true
					case "include", "prepend", "extend":
						info.hasMixin = true
					}
				}
			}
			suiteIdx.byID[n.Id()] = info
		}
		return true
	})

	b.rubyClasses = clsIdx
	b.rubySuites = suiteIdx
}

func (b *builder) rubyEnclosingSuites(n *node) []*rubySuiteInfo {
	if b.rubySuites == nil {
		return nil
	}
	var out []*rubySuiteInfo
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "call" {
			if info := b.rubySuites.byID[p.Id()]; info != nil {
				out = append(out, info)
			}
		}
	}
	slices.Reverse(out)
	return out
}

func (b *builder) rubyIsLocalMethod(n *node, name string) bool {
	if b.rubyImports != nil && b.rubyImports.localMethods[name] {
		return true
	}
	if b.rubyClasses != nil {
		for cls := rubyEnclosingClass(n); cls != nil; cls = rubyEnclosingClass(cls) {
			if info := b.rubyClasses.byID[cls.Id()]; info != nil && info.methods[name] {
				return true
			}
		}
	}
	for _, suite := range b.rubyEnclosingSuites(n) {
		if suite.methods[name] {
			return true
		}
	}
	return false
}

func (b *builder) rubyPrepareTest(u *unit, n, body *node, setup *[]event) {
	if kind(n) == "call" {
		_, _, skipped, ok := rubyIsExampleCall(b.source, n)
		if ok && skipped {
			u.skipped = true
		}
		// Check skip: / pending: metadata options on it/specify/example.
		for _, arg := range children(field(n, "arguments")) {
			if kind(arg) == "pair" {
				k := trimRubySymbol(b.text(field(arg, "key")))
				v := b.text(field(arg, "value"))
				if (k == "skip" || k == "pending") && v != "false" && v != "nil" {
					u.skipped = true
				}
			}
		}
		for _, suite := range b.rubyEnclosingSuites(n) {
			if suite.skipped {
				u.skipped = true
			}
		}
		// Lower lazy let / subject definitions that are referenced by the
		// example or its enclosing before hooks (plus eager let!/subject!).
		b.rubyLowerLets(u, n, body, setup)
	}
}

func rubyCollectRefs(s source, n *node, refs map[string]bool) {
	if n == nil {
		return
	}
	traverse(n, func(c *node) bool {
		switch kind(c) {
		case "identifier":
			refs[s.text(c)] = true
		case "call":
			if field(c, "receiver") == nil {
				if m := s.text(field(c, "method")); m != "" {
					refs[m] = true
				}
			}
		}
		return true
	})
}

func (b *builder) rubyLowerLets(u *unit, n, body *node, setup *[]event) {
	suites := b.rubyEnclosingSuites(n)
	if len(suites) == 0 {
		return
	}

	// Inner context overrides outer let/subject of the same name.
	effective := map[string]rubyLetDef{}
	var order []string
	seenOrder := map[string]bool{}
	for _, suite := range suites {
		for _, def := range suite.lets {
			effective[def.name] = def
			if !seenOrder[def.name] {
				seenOrder[def.name] = true
				order = append(order, def.name)
			}
		}
	}

	refs := map[string]bool{}
	rubyCollectRefs(b.source, body, refs)
	for _, suite := range suites {
		for _, hook := range suite.before {
			rubyCollectRefs(b.source, rubyBlockBody(hook), refs)
		}
	}

	// Fixed-point: include referenced lets (lazily) and eager let!/subject!.
	included := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for _, name := range order {
			if included[name] {
				continue
			}
			def := effective[name]
			if def.eager || refs[name] {
				included[name] = true
				rubyCollectRefs(b.source, def.body, refs)
				changed = true
			}
		}
	}

	// If the example references `subject` without any local `subject` block in
	// this file's enclosing suites, leave it unresolved.
	if refs["subject"] && !included["subject"] {
		*setup = append(*setup, event{
			op:   "unknown",
			at:   b.span(n),
			name: "unresolved subject",
		})
	}

	for _, name := range order {
		if !included[name] {
			continue
		}
		def := effective[name]
		stmts := children(def.body)
		if len(stmts) == 0 {
			continue
		}
		prevShadow := b.shadow
		prevRecv, prevTarget := b.receiver, b.targetReceiver
		b.shadow = map[string]bool{}
		b.receiver, b.targetReceiver = "self", "self"
		var letEvents []event
		for _, stmt := range stmts[:len(stmts)-1] {
			letEvents = append(letEvents, b.block(u, stmt, 0)...)
		}
		last := stmts[len(stmts)-1]
		letEvents = append(letEvents, event{
			op:      "bind",
			declare: true,
			at:      b.span(def.node),
			names:   []string{def.name},
			args:    []term{b.term(last, 0)},
		})
		b.receiver, b.targetReceiver = prevRecv, prevTarget
		b.shadow = prevShadow
		*setup = append(*setup, letEvents...)
	}
}

func (b *builder) rubySetupScope(_ *unit, n *node) SetupScope {
	if kind(n) == "method" {
		return b.rubyClassSetupScope(n)
	}
	if kind(n) == "call" {
		return b.rubySuiteSetupScope(n)
	}
	return SetupScope{}
}

func (b *builder) rubyClassSetupScope(n *node) SetupScope {
	clsNode := rubyEnclosingClass(n)
	if clsNode == nil || b.rubyClasses == nil {
		return SetupScope{}
	}
	info := b.rubyClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "self"}

	var chain []*rubyClassInfo
	visited := map[uintptr]bool{}
	hasUntrackedBase := false
	hasMixin := false
	hasMethodMissing := false

	cur := info
	for depth := 0; depth < 16 && cur != nil; depth++ {
		if visited[cur.node.Id()] {
			hasUntrackedBase = true
			break
		}
		visited[cur.node.Id()] = true
		chain = append(chain, cur)
		if cur.hasMixin {
			hasMixin = true
		}
		if cur.hasMethodMissing {
			hasMethodMissing = true
		}
		if cur.superclass == "" || cur.superclass == "Object" || isRubyMinitestBase(cur.superclass) {
			break
		}
		if local, ok := b.rubyClasses.byName[cur.superclass]; ok && local != nil {
			cur = local
			continue
		}
		hasUntrackedBase = true
		break
	}
	slices.Reverse(chain)

	if hasUntrackedBase || hasMixin {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "inherited setup",
		})
	}
	if hasMethodMissing {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "method_missing receiver",
		})
	}

	for _, c := range chain {
		if c.setup != nil {
			scope.Before = append(scope.Before, SetupHook{
				At:       b.span(c.setup),
				Body:     field(c.setup, "body"),
				Receiver: "self",
			})
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i].teardown != nil {
			scope.After = append(scope.After, SetupHook{
				At:       b.span(chain[i].teardown),
				Body:     field(chain[i].teardown, "body"),
				Receiver: "self",
			})
		}
	}
	return scope
}

func (b *builder) rubySuiteSetupScope(n *node) SetupScope {
	suites := b.rubyEnclosingSuites(n)
	if len(suites) == 0 {
		return SetupScope{Receiver: "self"}
	}
	scope := SetupScope{Receiver: "self"}
	for _, suite := range suites {
		if suite.shared || suite.hasSharedInclude {
			scope.Unknowns = append(scope.Unknowns, event{
				op:   "unknown",
				at:   b.span(suite.node),
				name: "shared example group",
			})
		}
		if suite.hasMixin {
			scope.Unknowns = append(scope.Unknowns, event{
				op:   "unknown",
				at:   b.span(suite.node),
				name: "inherited setup",
			})
		}
		if suite.hasAround {
			scope.Unknowns = append(scope.Unknowns, event{
				op:   "unknown",
				at:   b.span(suite.node),
				name: "around hook",
			})
		}
		if suite.hasMethodMissing {
			scope.Unknowns = append(scope.Unknowns, event{
				op:   "unknown",
				at:   b.span(suite.node),
				name: "method_missing receiver",
			})
		}
		for _, hook := range suite.before {
			scope.Before = append(scope.Before, SetupHook{
				At:       b.span(hook),
				Body:     rubyBlockBody(hook),
				Receiver: "self",
			})
		}
	}
	for i := len(suites) - 1; i >= 0; i-- {
		for j := len(suites[i].after) - 1; j >= 0; j-- {
			hook := suites[i].after[j]
			scope.After = append(scope.After, SetupHook{
				At:       b.span(hook),
				Body:     rubyBlockBody(hook),
				Receiver: "self",
			})
		}
	}
	return scope
}

func (b *builder) rubyDeclaredRows(_ *unit, n *node) (DeclaredRows, bool) {
	if kind(n) != "call" {
		return DeclaredRows{}, false
	}
	// Check if this example is directly inside an `.each do |...| ... end` loop.
	var eachCall *node
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch kind(p) {
		case "body_statement", "block_body", "do_block", "block":
			continue
		case "call":
			if field(p, "receiver") != nil && b.text(field(p, "method")) == "each" && field(p, "block") != nil {
				eachCall = p
			}
		}
		break
	}
	if eachCall == nil {
		return DeclaredRows{}, false
	}
	params := rubyBlockParams(b.source, eachCall)
	if len(params) == 0 {
		return DeclaredRows{Unknown: true}, true
	}
	recv := field(eachCall, "receiver")
	if kind(recv) == "constant" || kind(recv) == "identifier" {
		name := b.text(recv)
		suites := b.rubyEnclosingSuites(eachCall)
		for i := len(suites) - 1; i >= 0; i-- {
			if lit, ok := suites[i].constLiterals[name]; ok {
				recv = lit
				break
			}
		}
	}
	if kind(recv) == "array" {
		rows, ok := b.literalRows(recv)
		return DeclaredRows{Params: params, Rows: rows, Unknown: !ok}, true
	}
	if kind(recv) == "hash" {
		pairs := children(recv)
		if len(pairs) == 0 || len(pairs) > maxDeclaredRows {
			return DeclaredRows{Params: params, Unknown: true}, true
		}
		var rows [][]term
		for _, pair := range pairs {
			if kind(pair) != "pair" {
				return DeclaredRows{Params: params, Unknown: true}, true
			}
			rows = append(rows, []term{
				b.term(field(pair, "key"), 0),
				b.term(field(pair, "value"), 0),
			})
		}
		return DeclaredRows{Params: params, Rows: rows}, true
	}
	return DeclaredRows{Params: params, Unknown: true}, true
}
