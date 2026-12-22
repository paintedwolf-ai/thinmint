package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type kotlinClassInfo struct {
	node        *node
	name        string
	superclass  string
	kotestStyle string
	parent      *node
	fields      map[string]bool
	methods     map[string]bool
	before      []*node
	after       []*node
}

type kotlinClassIndex struct {
	byID   map[uintptr]*kotlinClassInfo
	byName map[string]*kotlinClassInfo
}

type kotlinSpecTest struct {
	name    string
	body    *node
	skipped bool
	cls     *kotlinClassInfo
	vars    map[string]bool
	before  []*node
	after   []*node
}

type kotlinSpecIndex struct {
	byCallID map[uintptr]*kotlinSpecTest
}

func kotlinAnnotations(n *node) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range children(n) {
		if kind(c) == "modifiers" {
			for _, m := range children(c) {
				if kind(m) == "annotation" {
					out = append(out, m)
				}
			}
			break
		}
	}
	return out
}

func kotlinAnnotationTypeName(s source, ann *node) string {
	for _, c := range children(ann) {
		switch kind(c) {
		case "user_type":
			raw := s.text(c)
			if i := strings.Index(raw, "<"); i >= 0 {
				raw = raw[:i]
			}
			return strings.TrimSpace(raw)
		case "constructor_invocation":
			for _, sub := range children(c) {
				if kind(sub) == "user_type" {
					raw := s.text(sub)
					if i := strings.Index(raw, "<"); i >= 0 {
						raw = raw[:i]
					}
					return strings.TrimSpace(raw)
				}
			}
		}
	}
	return ""
}

func kotlinAnnotationArgs(ann *node) []*node {
	for _, c := range children(ann) {
		if kind(c) == "constructor_invocation" {
			for _, sub := range children(c) {
				if kind(sub) == "value_arguments" {
					return children(sub)
				}
			}
		}
	}
	return nil
}

func kotlinFuncBody(n *node) *node {
	for _, c := range children(n) {
		if kind(c) == "function_body" {
			return c
		}
	}
	return nil
}

func kotlinEnclosingClass(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" || kind(p) == "object_declaration" {
			return p
		}
	}
	return nil
}

func kotlinQualifiedFuncName(s source, n *node) string {
	name := kotlinUnwrapName(s.text(field(n, "name")))
	if name == "" {
		return ""
	}
	var parts []string
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" || kind(p) == "object_declaration" {
			if cn := kotlinUnwrapName(s.text(field(p, "name"))); cn != "" {
				parts = append(parts, cn)
			}
		}
	}
	if len(parts) == 0 {
		return name
	}
	slices.Reverse(parts)
	parts = append(parts, name)
	return strings.Join(parts, ".")
}

func (s source) kotlinIsTestFunc(n *node) bool {
	if kind(n) != "function_declaration" || kotlinFuncBody(n) == nil {
		return false
	}
	for _, ann := range kotlinAnnotations(n) {
		if _, e, ok := s.kotlinImports.resolveAnnotation(s, ann); ok && e.Registration == "test" {
			return true
		}
	}
	return false
}

func kotlinPropertyName(s source, prop *node) string {
	for _, c := range children(prop) {
		if kind(c) == "variable_declaration" {
			for _, sub := range children(c) {
				if kind(sub) == "identifier" {
					return kotlinUnwrapName(s.text(sub))
				}
			}
		}
	}
	return ""
}

func (b *builder) kotlinKotestStyle(super string) string {
	if super == "" || b.kotlinImports == nil {
		return ""
	}
	pkg, simple, ok := b.kotlinImports.resolveType(b.source, super)
	if !ok {
		return ""
	}
	t, _, bound := b.fw.Bound(b.lang, fw.Import, pkg)
	if !bound {
		return ""
	}
	e, listed := t.Names[simple]
	if !listed || e.Registration != "suite" {
		return ""
	}
	return e.Variant
}

func (b *builder) kotlinClassSetupIndex(root *node) (*kotlinClassIndex, *kotlinSpecIndex) {
	idx := &kotlinClassIndex{
		byID:   map[uintptr]*kotlinClassInfo{},
		byName: map[string]*kotlinClassInfo{},
	}
	specs := &kotlinSpecIndex{
		byCallID: map[uintptr]*kotlinSpecTest{},
	}
	traverse(root, func(n *node) bool {
		if kind(n) != "class_declaration" && kind(n) != "object_declaration" {
			return true
		}
		info := &kotlinClassInfo{
			node:    n,
			name:    kotlinUnwrapName(b.text(field(n, "name"))),
			parent:  kotlinEnclosingClass(n),
			fields:  map[string]bool{},
			methods: map[string]bool{},
		}
		var specLambdas []*node
		for _, c := range children(n) {
			switch kind(c) {
			case "primary_constructor":
				for _, p := range children(c) {
					if kind(p) == "class_parameter" {
						// Constructor parameters with val/var declare class properties.
						isProp := false
						for i := uint(0); i < p.ChildCount(); i++ {
							ch := p.Child(i)
							if !ch.IsNamed() && (b.text(ch) == "val" || b.text(ch) == "var") {
								isProp = true
								break
							}
						}
						if isProp {
							for _, pc := range children(p) {
								if kind(pc) == "identifier" {
									info.fields[kotlinUnwrapName(b.text(pc))] = true
									break
								}
							}
						}
					}
				}
			case "delegation_specifiers":
				for _, ds := range children(c) {
					if kind(ds) != "delegation_specifier" {
						continue
					}
					for _, sub := range children(ds) {
						if kind(sub) == "constructor_invocation" {
							for _, ci := range children(sub) {
								switch kind(ci) {
								case "user_type":
									if info.superclass == "" {
										raw := b.text(ci)
										if i := strings.Index(raw, "<"); i >= 0 {
											raw = raw[:i]
										}
										info.superclass = strings.TrimSpace(raw)
									}
								case "value_arguments":
									for _, va := range children(ci) {
										for _, vac := range children(va) {
											if kind(vac) == "lambda_literal" {
												specLambdas = append(specLambdas, vac)
											}
										}
									}
								}
							}
						}
					}
				}
			case "class_body":
				for _, member := range children(c) {
					switch kind(member) {
					case "property_declaration":
						if fn := kotlinPropertyName(b.source, member); fn != "" {
							info.fields[fn] = true
						}
					case "function_declaration":
						if mn := kotlinUnwrapName(b.text(field(member, "name"))); mn != "" {
							info.methods[mn] = true
						}
						if kotlinFuncBody(member) == nil {
							continue
						}
						for _, ann := range kotlinAnnotations(member) {
							_, e, ok := b.kotlinImports.resolveAnnotation(b.source, ann)
							if !ok {
								continue
							}
							switch e.Effect {
							case fw.Setup:
								info.before = append(info.before, member)
							case fw.Teardown:
								info.after = append(info.after, member)
							}
						}
					case "anonymous_initializer":
						for _, sub := range children(member) {
							if kind(sub) == "block" {
								specLambdas = append(specLambdas, sub)
							}
						}
					}
				}
			}
		}

		info.kotestStyle = b.kotlinKotestStyle(info.superclass)
		idx.byID[n.Id()] = info
		if info.name != "" {
			if _, exists := idx.byName[info.name]; exists {
				idx.byName[info.name] = nil
			} else {
				idx.byName[info.name] = info
			}
		}
		if info.kotestStyle != "" {
			for _, body := range specLambdas {
				b.kotlinIndexKotestBlock(specs, info, body, info.name, false, nil, nil, nil)
			}
		}
		return true
	})
	return idx, specs
}

func (b *builder) kotlinIndexKotestBlock(specs *kotlinSpecIndex, info *kotlinClassInfo, blockNode *node, prefix string, skipped bool, vars map[string]bool, before, after []*node) {
	if blockNode == nil {
		return
	}
	curVars := map[string]bool{}
	for k := range vars {
		curVars[k] = true
	}
	curBefore := slices.Clone(before)
	curAfter := slices.Clone(after)
	for _, stmt := range children(blockNode) {
		if kind(stmt) == "property_declaration" {
			if fn := kotlinPropertyName(b.source, stmt); fn != "" {
				curVars[fn] = true
			}
			continue
		}
		if kind(stmt) != "call_expression" {
			continue
		}
		callee, _, args, lambda := kotlinUnpackCall(stmt)
		if lambda == nil {
			continue
		}
		// StringSpec: "test name" { ... } or "test name".config(enabled = false) { ... }
		if info.kotestStyle == "string" {
			if kind(callee) == "string_literal" {
				title := trim(b.text(callee))
				if title != "" {
					specs.byCallID[stmt.Id()] = &kotlinSpecTest{
						name:    prefix + "/" + title,
						body:    lambda,
						skipped: skipped || strings.HasPrefix(title, "!"),
						cls:     info,
						vars:    copyBoolMap(curVars),
						before:  slices.Clone(curBefore),
						after:   slices.Clone(curAfter),
					}
				}
				continue
			}
			if kind(callee) == "navigation_expression" && callee.NamedChildCount() >= 2 && kind(callee.NamedChild(0)) == "string_literal" {
				method := b.text(callee.NamedChild(callee.NamedChildCount() - 1))
				if method == "config" {
					title := trim(b.text(callee.NamedChild(0)))
					if title != "" {
						cfgSkip := skipped || strings.HasPrefix(title, "!")
						for _, arg := range args {
							if kind(arg) == "value_argument" && arg.NamedChildCount() == 2 &&
								b.text(arg.NamedChild(0)) == "enabled" && b.text(arg.NamedChild(1)) == "false" {
								cfgSkip = true
							}
						}
						specs.byCallID[stmt.Id()] = &kotlinSpecTest{
							name:    prefix + "/" + title,
							body:    lambda,
							skipped: cfgSkip,
							cls:     info,
							vars:    copyBoolMap(curVars),
							before:  slices.Clone(curBefore),
							after:   slices.Clone(curAfter),
						}
					}
					continue
				}
			}
		}

		if kind(callee) != "identifier" {
			continue
		}
		fnName := kotlinUnwrapName(b.text(callee))
		t, _, ok := b.fw.Bound(b.lang, fw.Import, "io.kotest.core.spec.style")
		if !ok {
			continue
		}
		entry, listed := t.Names[fnName]
		if !listed {
			continue
		}
		switch entry.Effect {
		case fw.Setup:
			curBefore = append(curBefore, lambda)
		case fw.Teardown:
			curAfter = append(curAfter, lambda)
		case fw.Registration:
			title := ""
			if len(args) > 0 {
				val := kotlinArgValue(args[0])
				if kind(val) == "string_literal" {
					title = trim(b.text(val))
				}
			}
			if title == "" {
				continue
			}
			fullName := prefix + "/" + title
			switch entry.Registration {
			case "test":
				if (info.kotestStyle == "fun" && fnName == "test") || (info.kotestStyle == "describe" && fnName == "it") {
					specs.byCallID[stmt.Id()] = &kotlinSpecTest{
						name:    fullName,
						body:    lambda,
						skipped: skipped || strings.HasPrefix(title, "!"),
						cls:     info,
						vars:    copyBoolMap(curVars),
						before:  slices.Clone(curBefore),
						after:   slices.Clone(curAfter),
					}
				}
			case "suite":
				b.kotlinIndexKotestBlock(specs, info, lambda, fullName, skipped || strings.HasPrefix(title, "!"), curVars, curBefore, curAfter)
			case "skip":
				switch fnName {
				case "xtest", "xit":
					specs.byCallID[stmt.Id()] = &kotlinSpecTest{
						name:    fullName,
						body:    lambda,
						skipped: true,
						cls:     info,
						vars:    copyBoolMap(curVars),
						before:  slices.Clone(curBefore),
						after:   slices.Clone(curAfter),
					}
				case "xdescribe", "xcontext":
					b.kotlinIndexKotestBlock(specs, info, lambda, fullName, true, curVars, curBefore, curAfter)
				}
			}
		}
	}
}

func copyBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (b *builder) isKotlinKnownBase(super string) bool {
	if super == "" || super == "Any" || super == "kotlin.Any" || super == "Object" || super == "java.lang.Object" {
		return true
	}
	if super == "junit.framework.TestCase" {
		return true
	}
	if b.kotlinKotestStyle(super) != "" {
		return true
	}
	return false
}

func (b *builder) kotlinSetupScope(_ *unit, n *node) SetupScope {
	if kind(n) == "call_expression" && b.kotlinSpecs != nil {
		if spec := b.kotlinSpecs.byCallID[n.Id()]; spec != nil {
			scope := SetupScope{Receiver: "this"}
			fields := map[string]bool{}
			if spec.cls != nil {
				for f := range spec.cls.fields {
					fields[f] = true
				}
			}
			for f := range spec.vars {
				fields[f] = true
			}
			b.classFields = fields
			for _, fn := range spec.before {
				scope.Before = append(scope.Before, SetupHook{
					At:       b.span(fn),
					Body:     fn,
					Receiver: "this",
				})
			}
			for _, fn := range spec.after {
				scope.After = append(scope.After, SetupHook{
					At:       b.span(fn),
					Body:     fn,
					Receiver: "this",
				})
			}
			return scope
		}
	}

	clsNode := kotlinEnclosingClass(n)
	if clsNode == nil || b.kotlinClasses == nil {
		return SetupScope{}
	}
	info := b.kotlinClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "this"}

	var nesting []*kotlinClassInfo
	for cur := info; cur != nil; {
		nesting = append(nesting, cur)
		if cur.parent == nil {
			break
		}
		cur = b.kotlinClasses.byID[cur.parent.Id()]
	}
	slices.Reverse(nesting)

	hasUntrackedBase := false
	fields := map[string]bool{}
	var allBefore []*node
	var allAfter []*node

	for _, cls := range nesting {
		var chain []*kotlinClassInfo
		visited := map[uintptr]bool{}
		cur := cls
		for depth := 0; depth < 16 && cur != nil; depth++ {
			if visited[cur.node.Id()] {
				hasUntrackedBase = true
				break
			}
			visited[cur.node.Id()] = true
			chain = append(chain, cur)
			if b.isKotlinKnownBase(cur.superclass) {
				break
			}
			if local, ok := b.kotlinClasses.byName[cur.superclass]; ok && local != nil {
				cur = local
				continue
			}
			hasUntrackedBase = true
			break
		}
		slices.Reverse(chain)
		for _, c := range chain {
			for f := range c.fields {
				fields[f] = true
			}
			allBefore = append(allBefore, c.before...)
		}
		for i := len(chain) - 1; i >= 0; i-- {
			allAfter = append(allAfter, chain[i].after...)
		}
	}

	b.classFields = fields

	if hasUntrackedBase {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "inherited setup",
		})
	}

	for _, fn := range allBefore {
		scope.Before = append(scope.Before, SetupHook{
			At:       b.span(fn),
			Body:     kotlinFuncBody(fn),
			Receiver: "this",
		})
	}
	for _, fn := range allAfter {
		scope.After = append(scope.After, SetupHook{
			At:       b.span(fn),
			Body:     kotlinFuncBody(fn),
			Receiver: "this",
		})
	}
	return scope
}

func (b *builder) kotlinPrepareTest(u *unit, n *node) {
	if kind(n) == "call_expression" && b.kotlinSpecs != nil {
		if spec := b.kotlinSpecs.byCallID[n.Id()]; spec != nil && spec.skipped {
			u.skipped = true
			return
		}
	}
	checkSkip := func(node *node) {
		for _, ann := range kotlinAnnotations(node) {
			_, e, ok := b.kotlinImports.resolveAnnotation(b.source, ann)
			if !ok {
				continue
			}
			if e.Registration == "skip" {
				u.skipped = true
				return
			}
			// The runner executes the tests that a factory method returns.
			u.hasSubtests = u.hasSubtests || e.Variant == "factory"
		}
	}
	checkSkip(n)
	for p := kotlinEnclosingClass(n); p != nil && !u.skipped; p = kotlinEnclosingClass(p) {
		checkSkip(p)
	}
}

func (b *builder) kotlinDeclaredRows(u *unit, n *node) (DeclaredRows, bool) {
	if kind(n) != "function_declaration" {
		return DeclaredRows{}, false
	}
	var (
		found   bool
		isParam bool
		out     DeclaredRows
	)
	for _, ann := range kotlinAnnotations(n) {
		_, e, ok := b.kotlinImports.resolveAnnotation(b.source, ann)
		if !ok {
			continue
		}
		if e.Registration == "test" && e.Variant == "parameterized" {
			isParam = true
		}
		if e.Registration != "rows" {
			continue
		}
		if found {
			return DeclaredRows{Unknown: true}, true
		}
		found = true
		switch e.Variant {
		case "values":
			rows, ok := b.kotlinValueSourceRows(ann)
			out = DeclaredRows{Rows: rows, Unknown: !ok}
		case "csv":
			rows, ok := b.kotlinCsvSourceRows(ann, len(u.params))
			out = DeclaredRows{Rows: rows, Unknown: !ok}
		default:
			out = DeclaredRows{Unknown: true}
		}
	}
	if !found && isParam {
		return DeclaredRows{Unknown: true}, true
	}
	return out, found
}

func (s source) kotlinLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "number_literal", "string_literal", "character_literal":
		return s.term(n, 0), true
	case "identifier":
		raw := s.text(n)
		if raw == "true" || raw == "false" || raw == "null" {
			return s.term(n, 0), true
		}
	case "unary_expression":
		if n.ChildCount() == 2 && !n.Child(0).IsNamed() {
			op := s.text(n.Child(0))
			sub := n.NamedChild(0)
			if (op == "-" || op == "+") && kind(sub) == "number_literal" {
				t := term{raw: s.text(n), at: s.span(n)}
				cleaned := strings.ReplaceAll(strings.TrimRight(t.raw, "lL"), "_", "")
				if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
					t.kind = "number"
				}
				return t, true
			}
		}
	}
	return term{}, false
}

func kotlinCollectionItems(n *node) []*node {
	if n == nil {
		return nil
	}
	switch kind(n) {
	case "collection_literal":
		return children(n)
	case "call_expression":
		callee, _, args, _ := kotlinUnpackCall(n)
		if kind(callee) == "identifier" {
			switch callee.Kind() {
			case "identifier":
				var items []*node
				for _, a := range args {
					items = append(items, kotlinArgValue(a))
				}
				return items
			}
		}
	}
	return []*node{n}
}

func (b *builder) kotlinValueSourceRows(ann *node) ([][]term, bool) {
	args := kotlinAnnotationArgs(ann)
	if len(args) != 1 || kind(args[0]) != "value_argument" || args[0].NamedChildCount() != 2 {
		return nil, false
	}
	val := args[0].NamedChild(1)
	if val == nil {
		return nil, false
	}
	var items []*node
	switch kind(val) {
	case "collection_literal":
		items = children(val)
	case "call_expression":
		callee, _, callArgs, _ := kotlinUnpackCall(val)
		name := b.text(callee)
		if !strings.HasSuffix(name, "ArrayOf") && name != "arrayOf" {
			return nil, false
		}
		for _, a := range callArgs {
			items = append(items, kotlinArgValue(a))
		}
	default:
		items = []*node{val}
	}
	if len(items) == 0 || len(items) > maxDeclaredRows {
		return nil, false
	}
	rows := make([][]term, 0, len(items))
	for _, item := range items {
		t, ok := b.kotlinLiteralTerm(item)
		if !ok {
			return nil, false
		}
		rows = append(rows, []term{t})
	}
	return rows, true
}

func (b *builder) kotlinCsvSourceRows(ann *node, paramCount int) ([][]term, bool) {
	args := kotlinAnnotationArgs(ann)
	if len(args) == 0 {
		return nil, false
	}
	var items []*node
	delimiter := ","
	for _, arg := range args {
		if kind(arg) != "value_argument" {
			continue
		}
		if arg.NamedChildCount() == 2 {
			k := b.text(arg.NamedChild(0))
			v := arg.NamedChild(1)
			switch k {
			case "value", "textBlock":
				if kind(v) == "collection_literal" {
					items = append(items, children(v)...)
				} else {
					items = append(items, v)
				}
			case "delimiter", "delimiterString":
				if d := trim(b.text(v)); d != "" {
					delimiter = d
				}
			default:
				return nil, false
			}
		} else if arg.NamedChildCount() == 1 {
			v := arg.NamedChild(0)
			if kind(v) == "collection_literal" {
				items = append(items, children(v)...)
			} else {
				items = append(items, v)
			}
		}
	}
	if len(items) == 0 || len(items) > maxDeclaredRows {
		return nil, false
	}
	rows := make([][]term, 0, len(items))
	for _, item := range items {
		if kind(item) != "string_literal" {
			return nil, false
		}
		raw := trim(b.text(item))
		parts := strings.Split(raw, delimiter)
		if paramCount > 0 && len(parts) != paramCount {
			return nil, false
		}
		at := b.span(item)
		row := make([]term, 0, len(parts))
		for _, p := range parts {
			cell := strings.TrimSpace(p)
			t := term{raw: cell, at: at}
			switch {
			case cell == "true" || cell == "false":
				t.kind = "bool"
			case cell == "" || cell == "null":
				t.kind = "null"
			default:
				if _, err := strconv.ParseInt(cell, 10, 64); err == nil {
					t.kind = "number"
				} else {
					t.kind = "text"
					t.raw = `"` + strings.Trim(cell, "'") + `"`
				}
			}
			row = append(row, t)
		}
		rows = append(rows, row)
	}
	return rows, true
}
