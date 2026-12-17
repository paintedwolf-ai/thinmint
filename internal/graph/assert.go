package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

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
	sub := source{path: s.path, lang: "rs", data: data, fw: s.fw}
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
				out = sub.apply(e, args)
				if e.Kind == "predicate" && !e.Negate {
					if x, ok := sub.variantCheck(args); ok {
						out = x
					}
				}
				// Macro operands were parsed in a synthetic context. Never publish
				// synthetic offsets as source positions.
				var retarget func([]term)
				retarget = func(args []term) {
					for i := range args {
						at := args[i].at
						base := s.span(group)
						const prefix = "fn thinmint(){observe("
						if out.name == "variant" || at.Start < len(prefix) || at.End > len(prefix)+len(raw)-2 {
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
						retarget(args[i].args)
					}
				}
				retarget(out.args)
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
	if s.lang == "go" {
		return true
	}
	if (s.lang == "js" || s.lang == "ts" || s.lang == "tsx") && s.bindings != nil && s.bindings.web != nil {
		if kind(fn) == "member_expression" && s.webRole(field(fn, "object"), 0) == "assert" {
			entry, _ := s.role("assert", s.text(field(fn, "property")))
			add(s.apply(entry, args))
			return false
		}
		if kind(fn) == "identifier" && s.webRole(fn, 0) == "assert" {
			entry, _ := s.role("assert", "assert")
			add(s.apply(entry, args))
			return false
		}
		if prefix == "assert" && method != "" {
			add(event{op: "unknown", at: s.span(n), name: "shadowed matcher"})
			return false
		}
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
		if e, listed := t.Names[method]; listed && e.Effect == fw.Interaction {
			add(s.apply(e, append([]*node{fn.NamedChild(0)}, args...)))
			return false
		}
	}
	return true
}
