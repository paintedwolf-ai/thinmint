package graph

import "slices"

const maxDeclaredRows = 256

// SetupHook describes one setup or teardown body attached to an enclosing
// class or suite for a test declaration.
type SetupHook struct {
	At       Span   // span of the hook declaration or registration
	Body     *node  // AST body to lower onto the test's path
	Receiver string // receiver parameter name in this hook (e.g. "self" or "cls"), if any
}

// SetupScope describes the enclosing setup and teardown hooks for one test
// declaration, along with any unknown setup events (e.g. inherited setup from
// an untracked base class or an unmodeled hook).
type SetupScope struct {
	Receiver string      // test declaration's receiver name (e.g. "self", "this"), if any
	Before   []SetupHook // setup hooks in execution order (e.g. setUpClass, then setUp)
	After    []SetupHook // teardown hooks in execution order (e.g. tearDown, then tearDownClass)
	Unknowns []event     // unknown events emitted before the test body
}

// DeclaredRows describes static parameter rows attached to a test declaration
// by an annotation, attribute, decorator, macro, or table loop.
type DeclaredRows struct {
	Params  []string // optional parameter names; when non-empty, replaces u.params
	Rows    [][]term // static rows to expand (capped at maxDeclaredRows)
	Unknown bool     // true when rows are dynamic, empty, or otherwise unresolvable
}

func (b *builder) attachDeclaredRows(u *unit, decl, root *node, record string, d DeclaredRows) {
	if len(d.Params) > 0 {
		u.params = d.Params
	}
	if d.Unknown || len(d.Rows) == 0 || len(d.Rows) > maxDeclaredRows {
		u.dynamicRows = true
		u.rows = nil
		return
	}
	u.rows = d.Rows
	b.parameterUses(u, root, record)
	if b.adapter.titleUses != nil && decl != nil {
		b.adapter.titleUses(b.source, u, field(decl, "arguments"))
	}
}

func (s source) literalRows(n *node) ([][]term, bool) {
	if !slices.Contains([]string{"list", "tuple", "array"}, kind(n)) {
		return nil, false
	}
	items := children(n)
	if len(items) == 0 || len(items) > maxDeclaredRows {
		return nil, false
	}
	rows := make([][]term, 0, len(items))
	for _, row := range items {
		if kind(row) == "tuple" || kind(row) == "array" {
			rows = append(rows, s.terms(children(row), 0))
		} else {
			rows = append(rows, []term{s.term(row, 0)})
		}
	}
	return rows, true
}

func (b *builder) lowerSetup(u *unit, scope SetupScope, setup *[]event) {
	if scope.Receiver != "" {
		u.receiver = scope.Receiver
	}
	*setup = append(*setup, scope.Unknowns...)
	knownChain := len(scope.Unknowns) == 0
	for _, hook := range scope.Before {
		if hook.Body == nil {
			continue
		}
		events := b.lowerHookBody(u, hook, scope.Receiver, knownChain)
		*setup = append(*setup, event{op: "setup", at: hook.At, name: scope.Receiver, body: events})
	}
	// Defer executes LIFO, so register teardown hooks in reverse execution order.
	for i := len(scope.After) - 1; i >= 0; i-- {
		hook := scope.After[i]
		if hook.Body == nil {
			continue
		}
		events := b.lowerHookBody(u, hook, scope.Receiver, knownChain)
		*setup = append(*setup, event{op: "defer", at: hook.At, body: events})
	}
}

func (b *builder) lowerHookBody(u *unit, hook SetupHook, targetReceiver string, knownChain bool) []event {
	prevShadow, prevAssigned := b.shadow, b.pyAssigned
	prevRecv, prevTarget := b.receiver, b.targetReceiver
	prevInSetup := b.inKnownSetupHook
	b.shadow = map[string]bool{}
	b.pyAssigned = map[string]bool{}
	if hook.Receiver != "" {
		b.shadow[hook.Receiver] = true
	}
	if b.adapter.enterScope != nil {
		b.adapter.enterScope(b, hook.Body)
	}
	b.receiver = hook.Receiver
	b.targetReceiver = targetReceiver
	b.inKnownSetupHook = knownChain
	events := b.block(u, hook.Body, 0)
	b.inKnownSetupHook = prevInSetup
	b.receiver, b.targetReceiver = prevRecv, prevTarget
	b.shadow, b.pyAssigned = prevShadow, prevAssigned
	if b.adapter.leaveScope != nil {
		b.adapter.leaveScope(b, prevShadow)
	}
	return events
}
