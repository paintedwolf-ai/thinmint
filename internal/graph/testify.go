package graph

import "strings"

func (u *unit) handle() string {
	if u.helper && len(u.params) > 0 {
		return u.params[0]
	}
	return u.testingParam
}

// Only an imported package and a bound test handle establish the matcher.
// Keep the handle outside the assertion operands, including inside helpers.
func (b *builder) testify(u *unit, n *node, name string) (event, bool) {
	alias, method, qualified := strings.Cut(name, ".")
	if !qualified {
		return event{}, false
	}
	pkg := b.goPackages[alias]
	if pkg != "github.com/stretchr/testify/assert" && pkg != "github.com/stretchr/testify/require" {
		return event{}, false
	}
	args := children(field(n, "arguments"))
	if b.shadow[alias] || len(args) < 2 || u.handle() == "" || b.text(args[0]) != u.handle() || u.rebound {
		return event{op: "unknown", name: "unresolved assertion receiver"}, true
	}
	args = args[1:]
	var e event
	switch method {
	case "NoError", "NoErrorf", "Nil", "Nilf":
		e = event{op: "check", name: "equal", args: []term{b.term(args[0], 0), {kind: "null", at: b.span(args[0])}}}
	case "Len", "Lenf":
		if len(args) < 2 {
			return event{op: "unknown", name: "unmodeled assertion"}, true
		}
		e = event{op: "check", name: "length", args: b.terms(args[:2], 0)}
	case "IsType", "IsTypef", "NotEqual", "NotEqualf":
		if len(args) < 2 {
			return event{op: "unknown", name: "unmodeled assertion"}, true
		}
		e = typeCheck(b.term(args[1], 0), b.term(args[0], 0), false)
		if method == "NotEqual" || method == "NotEqualf" {
			e.name = "not_equal"
			e.nullExclusion()
		}
	case "Equal", "Equalf", "NotContainsf", "Contains", "Containsf", "NotContains", "True", "False", "Error", "Errorf", "NotNil", "NotNilf", "Panics":
		e = b.check(method, args)
	default:
		return event{op: "check", name: "condition"}, true
	}
	if e.op == "check" {
		e.names = []string{pkg}
	}
	return e, true
}
