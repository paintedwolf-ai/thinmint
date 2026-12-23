package syntax

import (
	"slices"
	"strings"
)

// Go code names the kinds, fields and groups that it reads only through these
// types, so the loader can compare every name with the grammar.
type (
	kindRef  struct{ name string }
	fieldRef struct{ name string }
	groupRef struct{ name string }
)

// codeNames is what codecs and escapes name of one grammar.
type codeNames struct{ kinds, fields, groups []string }

var namedInCode = map[string]*codeNames{}

func namesIn(grammar string) *codeNames {
	if namedInCode[grammar] == nil {
		namedInCode[grammar] = &codeNames{}
	}
	return namedInCode[grammar]
}

func (n *codeNames) kind(name string) kindRef {
	n.kinds = append(n.kinds, name)
	return kindRef{name}
}

func (n *codeNames) all(names string) []kindRef {
	var out []kindRef
	for _, name := range strings.Fields(names) {
		out = append(out, n.kind(name))
	}
	return out
}

func (n *codeNames) field(name string) fieldRef {
	n.fields = append(n.fields, name)
	return fieldRef{name}
}

func (n *codeNames) group(name string) groupRef {
	n.groups = append(n.groups, name)
	return groupRef{name}
}

func (n *node) is(kinds ...kindRef) bool {
	return n != nil && slices.Contains(kinds, kindRef{n.symbol.name})
}

func (c *converter) within(n *node, g groupRef) bool { return c.is(n, c.groups[g.name]) }

// named checks the names that Go code uses against the grammar.
func (c *checker) named(n *codeNames) error {
	if n == nil {
		return nil
	}
	for _, k := range n.kinds {
		if !c.grammar.has(k) {
			return c.doc.Errorf("a codec or an escape names the kind %s, which the grammar lacks", k)
		}
	}
	for _, f := range n.fields {
		if !c.grammar.fields[f] {
			return c.doc.Errorf("a codec or an escape names the field %s, which the grammar lacks", f)
		}
	}
	for _, g := range n.groups {
		if c.groups[g] == nil {
			return c.doc.Errorf("a codec or an escape names the group %s, which the mapping lacks", g)
		}
	}
	return nil
}
