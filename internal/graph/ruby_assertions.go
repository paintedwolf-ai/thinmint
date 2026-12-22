package graph

import (
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (b *builder) rubyHasMethodMissingReceiver(n *node) bool {
	if b.rubyImports == nil || len(b.rubyImports.methodMissingClasses) == 0 || n == nil {
		return false
	}
	found := false
	traverse(n, func(c *node) bool {
		if found {
			return false
		}
		switch kind(c) {
		case "constant":
			if b.rubyImports.methodMissingClasses[b.text(c)] {
				found = true
				return false
			}
		case "identifier":
			if b.rubyDynamicReceivers != nil && b.rubyDynamicReceivers[b.text(c)] {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func (b *builder) rubyLowerCall(u *unit, n *node, add func(event)) bool {
	if kind(n) != "call" {
		return false
	}
	recv := field(n, "receiver")
	method := b.text(field(n, "method"))
	args := children(field(n, "arguments"))
	blk := field(n, "block")

	if method == "method_missing" || (recv != nil && b.rubyHasMethodMissingReceiver(recv)) {
		add(event{op: "unknown", at: b.span(n), name: "method_missing receiver"})
		return true
	}

	// Bare raise / fail statements.
	if recv == nil && !b.shadow[method] && !b.rubyIsLocalMethod(n, method) {
		switch method {
		case "raise":
			add(event{op: "throw", at: b.span(n)})
			return true
		case "fail":
			add(event{op: "fail", at: b.span(n), throws: true})
			return true
		}
	}

	// Ruby idiomatic collection.each do |item| ... end loop.
	if recv != nil && method == "each" && blk != nil {
		params := rubyBlockParams(b.source, n)
		itemName := ""
		if len(params) > 0 {
			itemName = params[len(params)-1]
		}
		add(event{
			op:   "loop",
			expr: "items",
			at:   b.span(n),
			name: itemName,
			args: []term{b.term(recv, 0)},
			body: b.block(u, field(blk, "body"), 0),
		})
		return true
	}

	// RSpec: expect(...).to / not_to / to_not <matcher>
	if recv != nil && kind(recv) == "call" && field(recv, "receiver") == nil && b.text(field(recv, "method")) == "expect" {
		if method == "to" || method == "not_to" || method == "to_not" {
			if b.shadow["expect"] || b.rubyIsLocalMethod(n, "expect") {
				add(event{op: "unknown", at: b.span(n), name: "shadowed matcher"})
				return true
			}
			return b.rubyLowerRSpecExpect(n, recv, method != "to", args, add)
		}
	}

	// Minitest::Spec: _(x).must_* / value(x).must_* / x.must_* / x.wont_*
	if recv != nil {
		if t, _, ok := b.fw.Role("rb", "minitest-expect"); ok {
			if entry, listed := t.Names[method]; listed {
				return b.rubyLowerMinitestSpec(n, recv, entry, args, add)
			}
		}
	}

	// Minitest assertions and RSpec skip/pending in bare or self-qualified position.
	if recv == nil || b.text(recv) == "self" {
		if b.shadow[method] || b.rubyIsLocalMethod(n, method) {
			return false
		}
		if t, _, ok := b.fw.Bound("rb", fw.Receiver, "self"); ok {
			if entry, listed := t.Names[method]; listed {
				return b.rubyLowerMinitestCall(u, n, entry, args, blk, add)
			}
		}
		if t, _, ok := b.fw.Bound("rb", fw.Global, "RSpec"); ok {
			if entry, listed := t.Names[method]; listed && entry.Effect == fw.Skip {
				u.skipped = true
				add(event{op: "skip", at: b.span(n)})
				return true
			}
		}
	}

	return false
}

func (b *builder) rubyLowerRSpecExpect(outer, expectCall *node, neg bool, toArgs []*node, add func(event)) bool {
	t, _, ok := b.fw.Role("rb", "rspec-expect")
	if !ok {
		return false
	}
	if len(toArgs) == 0 {
		add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
		return true
	}
	matcherNode := toArgs[0]
	expectArgs := children(field(expectCall, "arguments"))
	expectBlk := field(expectCall, "block")

	// Block expectation: expect { risky() }.to raise_error(...)
	if expectBlk != nil && len(expectArgs) == 0 {
		mName, mArgs, _, _ := rubyUnwrapMatcher(b.source, matcherNode)
		entry, listed := t.Names[mName]
		if !listed || (entry.Effect != fw.Check && entry.Effect != fw.Interaction) {
			add(event{op: "unknown", at: b.span(outer), name: "custom matcher"})
			return true
		}
		var allTerms []term
		for _, stmt := range children(field(expectBlk, "body")) {
			allTerms = append(allTerms, b.term(stmt, 0))
		}
		allTerms = append(allTerms, b.terms(mArgs, 0)...)
		name := entry.Kind
		if neg && name == "throws" {
			name = "condition"
		}
		add(event{
			op:    "check",
			name:  name,
			at:    b.span(outer),
			expr:  b.text(outer),
			fatal: entry.Fatal,
			args:  allTerms,
		})
		return true
	}

	if len(expectArgs) == 0 {
		add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
		return true
	}
	actualNode := expectArgs[0]
	if b.rubyHasMethodMissingReceiver(actualNode) {
		add(event{op: "unknown", at: b.span(outer), name: "method_missing receiver"})
		return true
	}

	// Compound matcher: expect(x).to m1.and(m2) or m1.or(m2).
	if conjuncts, hasOr := rubySplitCompoundMatcher(b.source, matcherNode); len(conjuncts) > 1 || hasOr {
		if hasOr || neg {
			add(event{
				op:     "check",
				name:   "condition",
				at:     b.span(outer),
				expr:   b.text(outer),
				fatal:  true,
				throws: true,
				args:   b.terms([]*node{actualNode, matcherNode}, 0),
			})
			return true
		}
		bt := bindChainSubject(&b.count, b.span(actualNode), b.term(actualNode, 0), add)
		rl := rubyAssertionLowerer{b}
		for _, m := range conjuncts {
			rl.lowerRSpecSingleMatcher(t, outer, actualNode, &bt, false, m, add)
		}
		return true
	}

	(rubyAssertionLowerer{b}).lowerRSpecSingleMatcher(t, outer, actualNode, nil, neg, matcherNode, add)
	return true
}

type rubyAssertionLowerer struct {
	b *builder
}

func rubySplitCompoundMatcher(s source, n *node) (conjuncts []*node, hasOr bool) {
	if kind(n) != "call" {
		return []*node{n}, false
	}
	recv := field(n, "receiver")
	if recv == nil {
		return []*node{n}, false
	}
	method := s.text(field(n, "method"))
	args := children(field(n, "arguments"))
	if method == "or" && len(args) == 1 {
		return nil, true
	}
	if method == "and" && len(args) == 1 {
		left, lOr := rubySplitCompoundMatcher(s, recv)
		right, rOr := rubySplitCompoundMatcher(s, args[0])
		if lOr || rOr {
			return nil, true
		}
		return append(left, right...), false
	}
	return []*node{n}, false
}

func (rl rubyAssertionLowerer) lowerRSpecSingleMatcher(t *fw.Table, outer, actualNode *node, boundActual *term, neg bool, matcherNode *node, add func(event)) {
	b := rl.b
	actualTerm := func() term {
		if boundActual != nil {
			return *boundActual
		}
		return b.term(actualNode, 0)
	}
	// Operator matcher: expect(x).to be > 0, expect(x).to be <= 5, expect(x).to be == 3
	if kind(matcherNode) == "binary" && b.text(field(matcherNode, "left")) == "be" {
		op := b.text(field(matcherNode, "operator"))
		right := field(matcherNode, "right")
		if cmp := rubyBeComparison(op, neg); cmp != "" && right != nil {
			check := event{
				op:     "check",
				name:   cmp,
				at:     b.span(outer),
				expr:   b.text(outer),
				fatal:  true,
				throws: true,
				args:   []term{actualTerm(), b.term(right, 0)},
			}
			if cmp == "not_equal" {
				check.nullExclusion()
			}
			add(check)
			return
		}
	}

	// Unwrap chained matcher calls like receive(:ping).with(1).once, be_within(d).of(x), or eq(3).
	mName, mArgs, withArgs, metaArgs := rubyUnwrapMatcher(b.source, matcherNode)
	if mName == "" {
		add(event{op: "unknown", at: b.span(outer), name: "custom matcher"})
		return
	}

	// A tolerance matcher such as be_within(delta) is completed by the link that
	// names its expected value and the unit of the delta.
	if entry := t.Names[mName]; entry.Kind == "allclose" {
		link := field(matcherNode, "receiver")
		meaning := entry.Labels[b.text(field(matcherNode, "method"))]
		var check event
		if len(mArgs) == 2 && field(link, "receiver") == nil && meaning != "" && !neg {
			if meaning != fw.Absolute {
				entry.Variant = meaning
			}
			check = b.apply(entry, append([]*node{actualNode}, mArgs...))
		} else {
			check = unmodeledCheck(b.source, entry, append([]*node{actualNode}, mArgs...))
		}
		if boundActual != nil {
			rebindCheckActual(&check, *boundActual)
		}
		check.at = b.span(outer)
		check.expr = b.text(outer)
		add(check)
		return
	}

	// Bare `be` with no arguments checks truthiness.
	if mName == "be" && len(mArgs) == 0 {
		check := event{
			op:     "check",
			name:   "truthy",
			at:     b.span(outer),
			expr:   b.text(outer),
			fatal:  true,
			throws: true,
			args:   []term{actualTerm()},
		}
		if neg {
			check.name = "falsy"
		}
		add(check)
		return
	}

	entry, listed := t.Names[mName]
	if !listed || (entry.Effect != fw.Check && entry.Effect != fw.Interaction) {
		add(event{op: "unknown", at: b.span(outer), name: "custom matcher"})
		return
	}

	checkArgs := mArgs
	if entry.Effect == fw.Interaction && len(withArgs) > 0 {
		for _, meta := range metaArgs {
			add(event{op: "eval", at: b.span(meta), args: []term{b.term(meta, 0)}})
		}
		checkArgs = withArgs
	}
	check := b.apply(entry, append([]*node{actualNode}, checkArgs...))
	if boundActual != nil {
		rebindCheckActual(&check, *boundActual)
	}
	rubyNormalizeEmptyCheck(&check, entry)
	if neg {
		rubyNegateCheck(&check)
	}
	check.at = b.span(outer)
	check.expr = b.text(outer)
	add(check)
}

func rubyUnwrapMatcher(s source, n *node) (name string, allArgs, withArgs, metaArgs []*node) {
	if n == nil {
		return "", nil, nil, nil
	}
	switch kind(n) {
	case "identifier":
		return s.text(n), nil, nil, nil
	case "call":
		// Walk down receiver chain (e.g. receive(:ping).with(1).once -> receive),
		// collecting steps outer-to-inner and then replaying inner-to-outer so
		// argument order is preserved for every step.
		cur := n
		type chainStep struct {
			method string
			args   []*node
		}
		var steps []chainStep
		for depth := 0; depth < 8 && kind(cur) == "call" && field(cur, "receiver") != nil; depth++ {
			steps = append(steps, chainStep{
				method: s.text(field(cur, "method")),
				args:   children(field(cur, "arguments")),
			})
			cur = field(cur, "receiver")
		}
		// Reverse steps to inner-to-outer order while keeping each step's own args in order.
		for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
			steps[i], steps[j] = steps[j], steps[i]
		}
		var rootName string
		var rootArgs []*node
		switch kind(cur) {
		case "call":
			if field(cur, "receiver") != nil {
				return "", nil, nil, nil
			}
			rootName = s.text(field(cur, "method"))
			rootArgs = children(field(cur, "arguments"))
		case "identifier":
			rootName = s.text(cur)
		default:
			return "", nil, nil, nil
		}
		allArgs = append(allArgs, rootArgs...)
		metaArgs = append(metaArgs, rootArgs...)
		for _, st := range steps {
			allArgs = append(allArgs, st.args...)
			if st.method == "with" {
				withArgs = append(withArgs, st.args...)
			} else {
				metaArgs = append(metaArgs, st.args...)
			}
		}
		return rootName, allArgs, withArgs, metaArgs
	}
	return "", nil, nil, nil
}

func rubyBeComparison(op string, neg bool) string {
	var name string
	switch op {
	case "<":
		name = "lt"
	case "<=":
		name = "le"
	case ">":
		name = "gt"
	case ">=":
		name = "ge"
	case "==":
		name = "equal"
	case "!=":
		name = "not_equal"
	default:
		return ""
	}
	if neg {
		switch name {
		case "lt":
			return "ge"
		case "le":
			return "gt"
		case "gt":
			return "le"
		case "ge":
			return "lt"
		case "equal":
			return "not_equal"
		case "not_equal":
			return "equal"
		}
	}
	return name
}

func (b *builder) rubyLowerMinitestSpec(outer, recv *node, entry fw.Entry, args []*node, add func(event)) bool {
	actualNode := recv
	// Unwrap _(actual) or value(actual) wrapper calls.
	if kind(recv) == "call" && field(recv, "receiver") == nil {
		wrapper := b.text(field(recv, "method"))
		if wrapper == "_" || wrapper == "value" {
			if b.shadow[wrapper] || b.rubyIsLocalMethod(outer, wrapper) {
				add(event{op: "unknown", at: b.span(outer), name: "shadowed matcher"})
				return true
			}
			wArgs := children(field(recv, "arguments"))
			wBlk := field(recv, "block")
			if wBlk != nil && len(wArgs) == 0 {
				var allTerms []term
				for _, stmt := range children(field(wBlk, "body")) {
					allTerms = append(allTerms, b.term(stmt, 0))
				}
				allTerms = append(allTerms, b.terms(args, 0)...)
				add(event{
					op:    "check",
					name:  entry.Kind,
					at:    b.span(outer),
					expr:  b.text(outer),
					fatal: entry.Fatal,
					args:  allTerms,
				})
				return true
			}
			if len(wArgs) == 0 {
				add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
				return true
			}
			actualNode = wArgs[0]
		}
	}

	if b.rubyHasMethodMissingReceiver(actualNode) {
		add(event{op: "unknown", at: b.span(outer), name: "method_missing receiver"})
		return true
	}

	check := b.apply(entry, append([]*node{actualNode}, args...))
	rubyNormalizeEmptyCheck(&check, entry)
	check.at = b.span(outer)
	check.expr = b.text(outer)
	add(check)
	return true
}

func (b *builder) rubyLowerMinitestCall(u *unit, n *node, entry fw.Entry, args []*node, blk *node, add func(event)) bool {
	switch entry.Effect {
	case fw.Skip:
		u.skipped = true
		add(event{op: "skip", at: b.span(n)})
		return true
	case fw.Failure:
		add(failureEvent(b.span(n), entry))
		return true
	case fw.Check, fw.Interaction:
		if entry.Kind == "throws" && blk != nil {
			var allTerms []term
			allTerms = append(allTerms, b.terms(args, 0)...)
			for _, stmt := range children(field(blk, "body")) {
				allTerms = append(allTerms, b.term(stmt, 0))
			}
			add(event{
				op:    "check",
				name:  "throws",
				at:    b.span(n),
				expr:  b.text(n),
				fatal: entry.Fatal,
				args:  allTerms,
			})
			return true
		}
		check := b.apply(entry, args)
		rubyNormalizeEmptyCheck(&check, entry)
		check.at = b.span(n)
		check.expr = b.text(n)
		add(check)
		return true
	}
	return false
}

func rubyNormalizeEmptyCheck(check *event, entry fw.Entry) {
	if entry.Kind == "length" && entry.Variant == "empty" && len(check.args) == 1 {
		check.args = append(check.args, term{kind: "number", raw: "0", at: check.args[0].at})
		check.variant = ""
		if entry.Negate {
			check.name = "not_length"
		}
	}
}

func rubyNegateCheck(check *event) {
	switch check.name {
	case "equal":
		check.name = "not_equal"
		check.nullExclusion()
	case "not_equal":
		check.name = "equal"
	case "identity":
		check.name = "nonidentity"
		check.nullExclusion()
	case "nonidentity":
		check.name = "identity"
	case "contains":
		check.name = "excludes"
	case "excludes":
		check.name = "contains"
	case "length":
		check.name = "not_length"
	case "not_length":
		check.name = "length"
	case "truthy":
		check.name = "falsy"
	case "falsy":
		check.name = "truthy"
	case "present":
		if len(check.args) == 1 {
			check.name = "equal"
			check.args = append(check.args, term{kind: "null", at: check.args[0].at})
		} else {
			check.name = "condition"
		}
	case "type", "pattern":
		check.variant = "negated"
	case "lt":
		check.name = "ge"
	case "le":
		check.name = "gt"
	case "gt":
		check.name = "le"
	case "ge":
		check.name = "lt"
	default:
		check.name = "condition"
	}
}
