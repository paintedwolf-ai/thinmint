package graph

import (
	"slices"
	"strconv"
	"strings"
)

func (b *builder) lowerNestedFunction(u *unit, n *node, depth int) []event {
	name := b.text(field(n, "name"))
	if u.test && b.usedLocals != nil && name != "" && !b.usedLocals[name] {
		return b.collectIdleChecks(u, field(n, "body"), depth)
	}
	if name != "" {
		return []event{{op: "bind", declare: true, names: []string{name}, args: []term{{at: b.span(n), kind: "closure", raw: name}}}}
	}
	return nil
}

func assignLiteralType(v *Value, kind string) {
	if v.Type != "" {
		return
	}
	if slices.Contains([]string{"text", "collection", "number", "bool"}, kind) {
		v.Type = kind
	} else if kind == "float" {
		v.Type = "number"
	}
}

func assignBinaryNumericType(v *Value, x term) {
	if v.Type == "" && x.kind == "expression" && len(v.Args) == 2 &&
		(x.name == "+" || x.name == "-" || x.name == "*" || x.name == "/" || x.name == "%") &&
		v.Args[0] != nil && v.Args[1] != nil &&
		v.Args[0].Type == "number" && v.Args[1].Type == "number" {
		v.Type = "number"
	}
}

func assignUnresolvedBuiltinType(f *frame, v *Value) {
	if f.u.lang == "py" && v.Kind == "call" && v.Name == "list" && !f.shadowedQuantifier("list") && len(v.Args) <= 1 {
		v.Type = "collection"
	}
}

func allTotalExprs(args []term) bool {
	for _, a := range args {
		if !totalExpr(a) {
			return false
		}
	}
	return true
}

func receiverTypeTracked(f *frame, rv *Value) bool {
	if rv == nil {
		return false
	}
	if rv.Origin != nil && (rv.Origin.Production || rv.Origin.Summary != nil) {
		return true
	}
	name := strings.TrimPrefix(rv.Name, "new ")
	name = strings.TrimSuffix(name, ".new")
	name = strings.TrimSuffix(name, "::new")
	name = strings.TrimPrefix(name, "&")
	name = strings.TrimSuffix(name, "{}")
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if f.p.resolve(f.u, name) != nil {
		return true
	}
	for _, u := range f.p.defs {
		if u != nil && (strings.HasPrefix(u.name, name+".") || strings.HasPrefix(u.name, name+"::") || strings.HasPrefix(u.name, "(*"+name+").") || strings.HasPrefix(u.name, "("+name+").")) {
			return true
		}
	}
	return false
}

// stableTargetID returns a byte-offset-free identity for a resolved unit that
// survives line shifts while distinguishing distinct same-named declarations
// in one file (by owner, scope, receiver, arity, and declaration order).
func stableTargetID(p *program, target *unit) string {
	if target == nil {
		return ""
	}
	base := target.Path + "#" + target.owner + "#" + target.scope + "#" + target.receiver + "#" + target.name + "/" + strconv.Itoa(len(target.params))
	if p == nil {
		return base
	}
	ord := 1
	for _, u := range p.defs {
		if u == nil || u == target {
			continue
		}
		if u.Path == target.Path && u.owner == target.owner && u.scope == target.scope && u.receiver == target.receiver && u.name == target.name && len(u.params) == len(target.params) && u.Start < target.Start {
			ord++
		}
	}
	if ord > 1 {
		return base + "#" + strconv.Itoa(ord)
	}
	return base
}
