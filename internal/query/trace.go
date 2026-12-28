package query

import "fmt"

type traceNode struct {
	op       string
	span     Span
	args     []string
	truth    Truth
	children []*traceNode
}

// TraceBinding records the bounded evaluation trace for one candidate subject
// tried by a rule selector, whether it matched, failed, or stayed unknown.
type TraceBinding struct {
	Subject         *Node
	Limited         bool // a bound left this candidate open
	Truth           Truth
	Decisive        *Step
	Steps           []Step
	ProofTruncated  bool // proof display step limit (maxSteps) reached
	BudgetExhausted bool // evaluation visit budget (maxVisits) exhausted
}

// TraceResult summarizes replaying one rule selector against a scope's roots.
type TraceResult struct {
	Bindings          []TraceBinding
	SelectorLimited   bool
	Incomplete        bool // selector reference was missing or incomplete
	BindingsTruncated bool // candidate binding display cap reached
	BudgetExhausted   bool // shared rule visit budget (maxVisits) exhausted
}

const maxTraceBindings = 64

// TraceRule replays one rule's selector against roots using the same shared
// maxVisits rule budget and memoization as Eval, and materializes a bounded
// structural trace and decisive cause for each candidate binding tried.
func (p *Plan) TraceRule(ruleID, scope string, roots map[string]any, fact func(string, []any) Truth) (TraceResult, error) {
	sel, ok := p.rules[ruleID]
	if !ok {
		return TraceResult{}, fmt.Errorf("unknown rule %q", ruleID)
	}
	var ruleScope string
	for _, r := range p.Rules {
		if r.ID == ruleID {
			ruleScope = r.Scope
			break
		}
	}
	if ruleScope != scope {
		return TraceResult{}, fmt.Errorf("rule %s has scope %s, expected %s", ruleID, ruleScope, scope)
	}
	e := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits}
	defer e.release()
	var res TraceResult
	var f frame
	values, missing := e.ref(sel.args[0], &f)
	set, ok := values.([]*Node)
	if missing || !ok {
		res.Incomplete = true
		res.SelectorLimited = e.limits.Limited()
	}
	if !ok {
		return res, nil
	}
	for _, v := range set {
		if !e.visit() {
			res.BudgetExhausted = true
			break
		}
		if v == nil {
			res.Incomplete = true
			continue
		}
		f[sel.slot] = v
		e.limits = 0
		truth := e.test(sel.args[1], &f)
		if e.budget < 0 {
			res.BudgetExhausted = true
			if len(res.Bindings) < maxTraceBindings {
				res.Bindings = append(res.Bindings, TraceBinding{
					Subject:         v,
					Truth:           Unknown,
					Decisive:        &Step{Op: "budget", Span: sel.span, Truth: Unknown},
					BudgetExhausted: true,
				})
			} else {
				res.BindingsTruncated = true
			}
			break
		}
		if len(res.Bindings) >= maxTraceBindings {
			res.BindingsTruncated = true
			continue
		}
		root := &traceNode{}
		tr := evaluation{plan: p, roots: roots, fact: fact, budget: maxVisits, tracing: true, trace: root, scratch: e.scratch}
		trTruth := tr.test(sel.args[1], &f)
		b := TraceBinding{
			Subject:         v,
			Truth:           truth,
			Limited:         e.limits.Limited(),
			Steps:           tr.proof,
			ProofTruncated:  tr.truncated,
			BudgetExhausted: tr.budget < 0,
		}
		if tr.budget < 0 {
			b.Truth = Unknown
			res.BudgetExhausted = true
			b.Decisive = &Step{Op: "budget", Span: sel.span, Truth: Unknown}
		} else if truth == True && trTruth != True {
			b.Truth = Unknown
			if len(root.children) > 0 {
				b.Decisive = decisiveCause(root.children[0])
			}
		} else if truth != True && len(root.children) > 0 {
			b.Decisive = decisiveCause(root.children[0])
		}
		res.Bindings = append(res.Bindings, b)
	}
	return res, nil
}

func refName(x *expression) string {
	if x == nil {
		return "?"
	}
	name := x.name
	if name == "" {
		name = "$"
	}
	if len(x.fields) == 0 {
		return name
	}
	out := name
	for _, field := range x.fields {
		out += "." + field
	}
	return out
}

func describeArgs(args []any) []string {
	if len(args) == 0 {
		return nil
	}
	ids := make([]string, len(args))
	for i, v := range args {
		ids[i] = describeArg(v)
	}
	return ids
}

func decisiveCause(n *traceNode) *Step {
	if n == nil || n.truth == True {
		return nil
	}
	switch n.op {
	case "all", "any":
		if n.op == "all" && n.truth == Unknown {
			for _, c := range n.children {
				if c.op == "complete" && c.truth == Unknown {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		for _, c := range n.children {
			if c.truth == n.truth {
				if s := decisiveCause(c); s != nil {
					return s
				}
			}
		}
	case "not":
		if n.truth == Unknown && len(n.children) > 0 {
			if s := decisiveCause(n.children[0]); s != nil {
				return s
			}
		}
		return &Step{Op: "not", Span: n.span, Args: n.args, Truth: n.truth}
	case "exists", "none", "every", "count":
		if n.truth == Unknown {
			for _, c := range n.children {
				if c.truth == Unknown {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		if n.op == "every" && n.truth == False {
			for _, c := range n.children {
				if c.truth == False {
					if s := decisiveCause(c); s != nil {
						return s
					}
				}
			}
		}
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	case "complete":
		if n.truth == Unknown && len(n.children) > 0 {
			if s := completenessCause(n.children[0]); s != nil {
				return s
			}
		}
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	default:
		for _, c := range n.children {
			if c.truth == n.truth {
				if s := decisiveCause(c); s != nil {
					return s
				}
			}
		}
	}
	return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
}

// A true fact can refute completeness. Keep its own truth distinct from the
// unknown conclusion of the guard.
func completenessCause(n *traceNode) *Step {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if c.truth == Unknown || (n.op == "none" && c.truth == True) || (n.op != "none" && c.truth == n.truth) {
			if s := completenessCause(c); s != nil {
				return s
			}
		}
	}
	if n.op != "none" && n.op != "any" && n.op != "exists" && n.op != "all" {
		return &Step{Op: n.op, Span: n.span, Args: n.args, Truth: n.truth}
	}
	return nil
}
