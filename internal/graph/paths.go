package graph

// BuildFlows populates t.Flows from the direct value dependencies in t.
// Edge kinds:
//   - receiver_member: explicit call receiver (v.Receiver -> v) or member base (v.Args[0] -> v)
//   - result_consumer: call result (u.Origin != nil) flowing into a downstream consumer v
//   - arg_param: actual call argument (arg in v.Args where v.Kind == "call") flowing into the call site value
//   - def_use: any other direct value dependency in v.Deps or v.Args
func (t *Test) BuildFlows() {
	if t == nil {
		return
	}
	t.Flows = nil
	type pair struct{ from, to *Value }
	seen := map[pair]bool{}
	add := func(from, to *Value, kind string) {
		if from == nil || to == nil || from == to {
			return
		}
		p := pair{from, to}
		if seen[p] {
			return
		}
		seen[p] = true
		t.Flows = append(t.Flows, &FlowEdge{From: from, To: to, Kind: kind})
	}
	visited := map[*Value]bool{}
	var all []*Value
	var enqueue func(v *Value)
	enqueue = func(v *Value) {
		if v == nil || visited[v] {
			return
		}
		visited[v] = true
		all = append(all, v)
		if v.Receiver != nil {
			enqueue(v.Receiver)
		}
		for _, a := range v.Args {
			enqueue(a)
		}
		for _, d := range v.Deps {
			enqueue(d)
		}
	}
	for _, v := range t.Values {
		enqueue(v)
	}
	for _, c := range t.Checks {
		if c == nil {
			continue
		}
		for _, op := range c.Operands {
			enqueue(op)
		}
		for _, ctrl := range c.Controls {
			enqueue(ctrl)
		}
		enqueue(c.Message)
		enqueue(c.Caught)
	}
	for _, op := range t.Operations {
		if op == nil {
			continue
		}
		for _, arg := range op.Arguments {
			enqueue(arg)
		}
		for _, res := range op.Results {
			enqueue(res)
		}
	}
	for _, v := range all {
		if v.Receiver != nil {
			add(v.Receiver, v, "receiver_member")
		}
		if v.Kind == "member" && len(v.Args) > 0 {
			add(v.Args[0], v, "receiver_member")
		}
		for i, arg := range v.Args {
			if arg == nil {
				continue
			}
			if v.Kind == "member" && i == 0 {
				continue
			}
			switch {
			case arg.Origin != nil:
				add(arg, v, "result_consumer")
			case v.Kind == "call":
				add(arg, v, "arg_param")
			default:
				add(arg, v, "def_use")
			}
		}
		for _, dep := range v.Deps {
			if dep == nil {
				continue
			}
			if dep.Origin != nil {
				add(dep, v, "result_consumer")
			} else {
				add(dep, v, "def_use")
			}
		}
	}
}
