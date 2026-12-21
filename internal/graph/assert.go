package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func retargetTerms(base Span, rawLen int, variant bool, args []term) {
	const prefix = "fn thinmint(){observe("
	for i := range args {
		at := args[i].at
		if variant || at.Start < len(prefix) || at.End > len(prefix)+rawLen-2 {
			args[i].at = base
		} else {
			delta := base.Start + 1 - len(prefix)
			at.Start += delta
			at.End += delta
			if at.Line == 1 {
				at.Column += base.Column - len(prefix)
			}
			at.Line += base.Line - 1
			args[i].at = at
		}
		retargetTerms(base, rawLen, variant, args[i].args)
	}
}

func (s source) rustMacroArgs(n *node) ([]term, bool) {
	group := n.NamedChild(n.NamedChildCount() - 1)
	raw := s.text(group)
	if len(raw) < 2 || len(raw) > 65536 {
		return nil, false
	}
	data := []byte("fn thinmint(){observe(" + raw[1:len(raw)-1] + ");}")
	sub := source{path: s.path, lang: "rs", adapter: s.adapter, data: data, fw: s.fw}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(sub)
	if err != nil || tree.RootNode().HasError() {
		if tree != nil {
			tree.Close()
		}
		return nil, false
	}
	defer tree.Close()
	var args []term
	found := false
	traverse(tree.RootNode(), func(c *node) bool {
		if kind(c) == "call_expression" {
			args = sub.terms(children(field(c, "arguments")), 0)
			retargetTerms(s.span(group), len(raw), false, args)
			found = true
			return false
		}
		return true
	})
	return args, found
}

func (s source) rustCheck(n *node, e fw.Entry) event {
	return s.rustOperands(n, e, 0)
}
func (s source) rustOperands(n *node, e fw.Entry, arity int) event {
	// Rust exposes token trees for macro bodies. Reparse operands as an argument
	// list in the Rust grammar rather than splitting on commas.
	group := n.NamedChild(n.NamedChildCount() - 1)
	raw := s.text(group)
	if len(raw) < 2 || len(raw) > 65536 {
		return event{op: "check", name: "condition"}
	}
	data := []byte("fn thinmint(){observe(" + raw[1:len(raw)-1] + ");}")
	sub := source{path: s.path, lang: s.lang, adapter: s.adapter, data: data, fw: s.fw}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(sub)
	if err != nil {
		return event{op: "check", name: "condition"}
	}
	defer tree.Close()
	var out = event{op: "check", name: "condition"}
	if !tree.RootNode().HasError() {
		traverse(tree.RootNode(), func(c *node) bool {
			if kind(c) == "call_expression" {
				args := children(field(c, "arguments"))
				if arity != 0 && len(args) != arity {
					return false
				}
				if e.Kind == "variant" {
					if x, ok := sub.variantPattern(args); ok {
						out = x
					} else if len(args) > 0 {
						out = event{op: "check", name: "condition", args: []term{sub.term(args[0], 0)}}
					}
				} else {
					out = sub.apply(e, args)
					if e.Kind == "predicate" && !e.Negate {
						if x, ok := sub.variantCheck(args); ok {
							out = x
						}
					}
				}
				// Macro operands were parsed in a synthetic context. Never publish
				// synthetic offsets as source positions.
				retargetTerms(s.span(group), len(raw), out.name == "variant", out.args)
				return false
			}
			return true
		})
	}
	return out
}
func (s source) call(n *node, add func(event)) bool {
	fn := field(n, "function")
	name := s.text(fn)
	args := children(field(n, "arguments"))
	prefix, method, _ := strings.Cut(name, ".")
	if s.adapter.skipDirectCall {
		return true
	}
	if method == "" {
		method = name
	}
	for _, k := range []string{fw.Receiver, fw.Global} {
		// A binding that gives a name a role, such as expect, is not a namespace.
		if _, bind, e, ok := s.fw.Name(s.lang, k, prefix, method); ok && bind.Role == "" && (e.Effect == fw.Check || e.Effect == fw.Interaction) {
			add(s.apply(e, args))
			return false
		}
	}
	if t, _, ok := s.fw.Bound(s.lang, fw.Member, "double"); ok && kind(fn) != "identifier" {
		lastMethod := method
		if dot := strings.LastIndex(name, "."); dot >= 0 {
			lastMethod = name[dot+1:]
		}
		if e, listed := t.Names[lastMethod]; listed && e.Effect == fw.Interaction {
			add(s.apply(e, append([]*node{fn.NamedChild(0)}, args...)))
			return false
		}
	}
	return true
}

// checkRecorder records assertion checks and idle checks onto a test frame.
type checkRecorder struct {
	f *frame
}

func (cr checkRecorder) check(e event) {
	f := cr.f
	if e.name == "chain" {
		f.chainedChecks(e)
		return
	}
	var ops []*Value
	for _, arg := range e.args {
		ops = append(ops, f.resolve(arg))
	}
	cr.recordCheck(e, ops)
}

func (cr checkRecorder) recordCheck(e event, ops []*Value) {
	f := cr.f
	if ad := adapterFor(f.u.lang); ad.validateCheck != nil {
		if reason, invalid := ad.validateCheck(f, e); invalid {
			f.test.declarationUnknown(reason, e.at)
			return
		}
	}
	c := &Check{Span: e.at, Controls: slices.Clone(f.controls), Kind: e.name, Expr: e.expr, Bare: e.bare, Variant: e.variant, Inert: e.name == "inert", Idle: e.idle, BroadFailure: e.broadFailure, AmbiguousFailure: e.ambiguousFailure, Unsettled: e.unsettled, Operands: ops}
	if e.competingFailure.Path != "" {
		sp := e.competingFailure
		c.CompetingFailure = &sp
		c.CompetingFailureLabel = e.competingFailureLabel
	}
	if len(e.names) == 1 && e.names[0] != "" {
		c.Caught = f.vars[e.names[0]]
	}
	if len(ops) >= 2 && ops[0] != nil && ops[1] != nil {
		if isValueCheckKind(c.Kind) && ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
		} else if c.Kind == "equal" && ops[0].Wildcard && !ops[1].Wildcard {
			c.Kind = "present"
			c.Variant = "wildcard"
			c.Operands = []*Value{ops[1], ops[0]}
		} else if c.Kind == "subset" && c.Variant == "object" && ops[1].Kind == "collection" && len(ops[1].Args) == 0 {
			c.Kind = "present"
			c.Variant = "empty_pattern"
		}
	}
	if e.hasMsg {
		c.Message = f.resolve(e.msg)
	}
	if f.caller != nil {
		c.CallSite = f.caller.Span
	}
	if e.fatal {
		c.Fatal = true
	}
	for _, arg := range e.args {
		c.Original = append(c.Original, arg.raw)
	}
	if e.name == "condition" {
		f.test.callUnknown("unmodeled assertion", e.at, nil, ops)
	}
	c.State = f.state
	f.test.Checks = append(f.test.Checks, c)
	if !e.idle {
		f.steps = append(f.steps, instruction{at: e.at, op: "check", check: c})
	}
}

func (cr checkRecorder) recordIdleChecks(events []event) {
	for _, e := range events {
		if e.op == "check" && e.name != "inert" {
			e.idle = true
			cr.check(e)
		}
		if len(e.body) > 0 {
			cr.recordIdleChecks(e.body)
		}
		if len(e.other) > 0 {
			cr.recordIdleChecks(e.other)
		}
	}
}
