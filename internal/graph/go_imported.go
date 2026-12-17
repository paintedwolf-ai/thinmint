package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (u *unit) handle() string {
	if u.helper && len(u.params) > 0 {
		return u.params[0]
	}
	return u.testingParam
}

// Only an imported package and a bound test handle establish the matcher.
// Keep the handle outside the assertion operands, including inside helpers.
func (b *builder) goImported(u *unit, n *node, name string) (event, bool) {
	alias, method, qualified := strings.Cut(name, ".")
	if !qualified {
		return event{}, false
	}
	t, bind, ok := b.fw.Bound(b.lang, fw.Import, b.goPackages[alias])
	if !ok || len(t.Names) == 0 && t.Unlisted == nil {
		return event{}, false
	}
	args := children(field(n, "arguments"))
	if bind.HandleFirst {
		if b.shadow[alias] || len(args) < 2 || u.handle() == "" || b.text(args[0]) != u.handle() || u.rebound {
			return event{op: "unknown", name: "unresolved assertion receiver"}, true
		}
		args = args[1:]
	}
	e, listed := t.Names[method]
	if !listed {
		return event{op: "check", name: "condition"}, true
	}
	x := b.apply(e, args)
	if x.op == "check" {
		x.fatal = bind.Fatal
	}
	return x, true
}
