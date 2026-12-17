package graph

// A forwarding rule passes a single arm's expr operands in order.
// No token expansion, external resolution or generated code is involved.
type rustForward struct {
	target string
	arity  int
	end    uint
}

func (s source) rustWrappers(root *node) map[string]rustForward {
	out := map[string]rustForward{}
	traverse(root, func(n *node) bool {
		if kind(n) == "use_declaration" {
			traverse(n, func(c *node) bool {
				if kind(c) == "identifier" {
					out[s.text(c)] = rustForward{}
				}
				return true
			})
			return false
		}
		if kind(n) != "macro_definition" {
			return true
		}
		name := s.text(field(n, "name"))
		if _, ok := out[name]; ok || n.Parent().Id() != root.Id() || n.HasError() || n.NamedChildCount() != 2 || n.EndByte()-n.StartByte() > 4096 {
			out[name] = rustForward{}
			return false
		}
		out[name] = s.rustArm(n)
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
	switch target {
	case "assert_eq", "assert_ne":
		if count < 2 {
			return rustForward{}
		}
	case "assert":
		if count < 1 {
			return rustForward{}
		}
	default:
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
		args := children(field(n, "arguments"))
		if len(args) != 2 || kind(args[1]) != "call_expression" {
			return false
		}
		variant := sub.text(field(args[1], "function"))
		switch variant {
		case "Ok", "Err", "Some":
		default:
			return false
		}
		pat := children(field(args[1], "arguments"))
		if len(pat) != 1 {
			return false
		}
		out = event{op: "check", name: "variant", variant: variant, args: []term{sub.term(args[0], 0)}}
		if sub.text(pat[0]) != "_" {
			v := sub.term(pat[0], 0)
			switch v.kind {
			case "number", "text", "bool":
				out.args = append(out.args, v)
			default:
				out = event{}
			}
		}
		return false
	})
	return out, out.name != ""
}
