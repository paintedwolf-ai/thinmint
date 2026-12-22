package graph

import (
	"math/bits"
	"slices"
	"strings"
)

// A transfer is immutable. Registers 0..arity-1 are caller values. The
// remaining registers form a DAG in evaluation order. Only formal parameter
// indices and definition-local source facts survive between invocations.
type transfer struct {
	write   *event
	values  []register
	checks  []checkSite
	returns []int
	uses    uint64
	guard   int
	arity   int
}
type register struct {
	term   term
	args   []int
	inputs uint64
}
type checkSite struct {
	event event
	args  []int
}

func compileTransfer(lang string, params []string, body []event) *transfer {
	if len(params) > 64 || len(body) == 0 || len(body) > 64 {
		return nil
	}
	t := &transfer{guard: -1, arity: len(params)}
	names := make(map[string]int)
	for i, name := range params {
		if _, exists := names[name]; exists || name == "" {
			return nil
		}
		names[name] = i
		t.values = append(t.values, register{inputs: 1 << i})
	}
	var bind func(term) int
	bind = func(x term) int {
		if len(t.values) >= 256 {
			return -1
		}
		switch x.kind {
		case "id":
			i, ok := names[x.raw]
			if !ok || x.typ != "" {
				return -1
			}
			t.uses |= t.values[i].inputs
			return i
		case "expression":
			switch x.name {
			case "+", "-", "*", "==", "!=", "<", ">", "<=", ">=", "!", "not":
				if len(x.args) < 1 || len(x.args) > 2 {
					return -1
				}
			case "interpolate":
				if len(x.args) < 1 {
					return -1
				}
			default:
				return -1
			}
		case "text":
			if strings.Contains(x.raw, "${") || len(x.raw) == 0 || !strings.ContainsRune("'\x22`", rune(x.raw[0])) {
				return -1
			}
		case "collection", "number", "bool", "null":
		default:
			return -1
		}
		r := register{term: x}
		for _, arg := range x.args {
			i := bind(arg)
			if i < 0 {
				return -1
			}
			r.args = append(r.args, i)
			r.inputs |= t.values[i].inputs
		}
		if len(t.values) >= 256 {
			return -1
		}
		t.values = append(t.values, r)
		return len(t.values) - 1
	}
	for index, e := range body {
		if t.write != nil {
			// A returned receiver or alias could also depend on the stored data.
			// Summarize only independent literal responses after a store.
			if e.op != "return" || len(e.args) != 1 || !slices.Contains([]string{"number", "text", "bool", "null"}, e.args[0].kind) {
				return nil
			}
		}
		if e.op == "write" {
			// Only an unconditional store through a formal receiver. No reads of
			// mutable fields are permitted in a transfer.
			if index != 0 || len(e.args) != 2 {
				return nil
			}
			recv := writeTargetReceiver(e.args[0])
			if recv == "" {
				return nil
			}
			if _, ok := names[recv]; !ok || bind(e.args[1]) < 0 {
				return nil
			}
			t.write = &e
			continue
		}
		var refs []int
		for _, x := range e.args {
			i := bind(x)
			if i < 0 {
				return nil
			}
			refs = append(refs, i)
		}
		switch e.op {
		case "bind":
			if len(e.names) != 1 || len(refs) != 1 || (!e.declare && !adapterFor(lang).functionScopedBind) {
				return nil
			}
			if _, exists := names[e.names[0]]; exists {
				return nil
			}
			names[e.names[0]] = refs[0]
		case "check":
			if e.name == "condition" || e.name == "chain" {
				return nil
			}
			t.checks = append(t.checks, checkSite{e, refs})
		case "return":
			if index != len(body)-1 || len(refs) == 0 || len(refs) > 32 {
				return nil
			}
			t.returns = refs
		case "if":
			// Both arms must return, with no intervening effects or joins.
			if len(refs) != 1 || len(e.body) != 1 {
				return nil
			}
			alt := e.other
			if len(alt) == 0 {
				alt = body[index+1:]
			} else if index != len(body)-1 {
				return nil
			}
			if len(alt) != 1 || alt[0].op != "return" || e.body[0].op != "return" || len(e.body[0].args) != 1 || len(alt[0].args) != 1 {
				return nil
			}
			yes, no := bind(e.body[0].args[0]), bind(alt[0].args[0])
			if yes < 0 || no < 0 || len(t.values) >= 256 {
				return nil
			}
			t.guard = refs[0]
			if yes == no {
				t.returns = []int{yes}
			} else {
				t.returns = []int{len(t.values)}
				t.values = append(t.values, register{term: term{at: e.at, kind: "choice"}, args: []int{t.guard, yes, no}, inputs: t.values[t.guard].inputs | t.values[yes].inputs | t.values[no].inputs})
			}
			return t
		default:
			return nil
		}
	}
	return t
}

func (t *transfer) apply(f *frame, o *Operation) {
	vals := make([]*Value, len(t.values))
	copy(vals[:t.arity], o.Arguments)
	for i, arg := range o.Arguments {
		if t.uses&(1<<i) != 0 {
			arg.Used = true
		}
	}
	for i := t.arity; i < len(t.values); i++ {
		r := t.values[i]
		x := r.term
		v := &Value{Span: x.at, Kind: x.kind, Name: x.name, Raw: x.raw, Type: x.typ}
		if v.Type == "" && (x.kind == "text" || x.kind == "collection" || x.kind == "number" || x.kind == "bool") {
			v.Type = x.kind
		}
		for _, j := range r.args {
			v.Args = append(v.Args, vals[j])
		}
		v.Deps = slices.Clone(v.Args)
		if x.kind == "choice" && v.Args[1].Type == v.Args[2].Type {
			v.Type = v.Args[1].Type
		}
		propagateReads(v)
		vals[i] = f.add(v)
	}
	s := o.Summary
	s.Complete = true
	if t.write != nil {
		target := f.vars[writeTargetReceiver(t.write.args[0])]
		target.Used = true
		o.Effects = append(o.Effects, &Effect{Span: t.write.at, Kind: "write", Subject: target})
		f.state++
	}
	if t.guard >= 0 {
		s.Guards = []*Value{vals[t.guard]}
	}
	for _, site := range t.checks {
		var operands []*Value
		for _, i := range site.args {
			operands = append(operands, vals[i])
		}
		(checkRecorder{f}).recordCheck(site.event, operands)
	}
	for _, i := range t.returns {
		f.ret = append(f.ret, vals[i])
		out := &Output{Span: vals[i].Span, Complete: true}
		if i < t.arity && t.write == nil {
			out.Identity = vals[i]
			out.Span = s.Span
		}
		for mask := t.values[i].inputs; mask != 0; mask &= mask - 1 {
			arg := o.Arguments[bits.TrailingZeros64(mask)]
			if !slices.Contains(out.Inputs, arg) {
				out.Inputs = append(out.Inputs, arg)
			}
		}
		s.Outputs = append(s.Outputs, out)
	}
}

// Restrict production control to one conditional selecting two direct
// returns. Validate the bound scalar expressions separately in compileTransfer.
func guardedReturns(body *node) bool {
	if body.NamedChildCount() > 4 {
		return false
	}
	list := func(n *node) []*node {
		items := children(n)
		if len(items) == 1 && kind(items[0]) == "statement_list" {
			return children(items[0])
		}
		return items
	}
	stmts := list(body)
	if len(stmts) == 0 || len(stmts) > 2 || kind(stmts[0]) != "if_statement" {
		return false
	}
	branch := stmts[0]
	if field(branch, "initializer") != nil {
		return false
	}
	yes := list(field(branch, "consequence"))
	if len(yes) != 1 || kind(yes[0]) != "return_statement" {
		return false
	}
	alt := field(branch, "alternative")
	if len(stmts) == 2 {
		return alt == nil && kind(stmts[1]) == "return_statement"
	}
	if kind(alt) == "else_clause" {
		alt = alt.NamedChild(0)
	}
	no := list(alt)
	return len(no) == 1 && kind(no[0]) == "return_statement"
}

func writeTargetReceiver(x term) string {
	if x.kind == "member" && x.receiver != "" {
		return x.receiver
	}
	if x.kind == "expression" && x.name == "index" && len(x.args) == 2 && x.args[0].kind == "id" && x.args[0].raw != "" && isPureIndexKey(x.args[1]) {
		return x.args[0].raw
	}
	return ""
}

func isPlainContainer(v *Value) bool {
	return v != nil && !v.Unknown && v.Origin == nil && v.ShapeKind == MappingLiteral
}

func isPureIndexKey(x term) bool {
	switch x.kind {
	case "text", "number", "bool":
		return true
	}
	return false
}
