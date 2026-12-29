package query

import (
	"fmt"
	"slices"
	"testing"
)

// An ordinary graph with no test vocabulary also exercises the public host boundary.
var toy = Registry{
	Fields: map[string]map[string]string{
		"Program": {"blocks": "[]Block", "entry": "Block"},
		"Block":   {"visited": "[]Item", "limit": "Count"},
		"Item":    {},
	},
	Scopes:    map[string]map[string]string{"unit": {"program": "Program"}},
	Facts:     map[string][]string{"contains": {"[]T", "T"}, "same": {"T", "T"}, "active": {"Item"}},
	Witnesses: map[string][]string{"trace": {"Block"}},
}

const predYAML = `schema: thinmint.rules/v1
predicates:
  - name: scope.some
    params: [{body: Block}]
    where:
      exists:
        from: body.visited
        as: block
        where:
          call: [scope.marked, block]
  - name: scope.marked
    params: [{value: Item}]
    where:
      fact: [active, value]
`
const predJSON = `{
  "schema": "thinmint.rules/v1",
  "predicates": [
   {"name":"scope.marked","params":[{"value":"Item"}],"where":{"fact":["active","value"]}},
   {"name":"scope.some","params":[{"body":"Block"}],"where":{"exists":{
      "from":"body.visited","as":"block","where":{"call":["scope.marked","block"]}
   }}}
  ]
}`

func rule(where string) Source {
	return Source{Name: "rule.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: Sample
    title: Find an active item
    scope: unit
    severity: low
    claim: cannot_fail
    risk: The block contains an active item.
    advice: Inspect item state.
    witness: trace
    select:
      from: program.blocks
      as: block
      where: ` + where + "\n")}
}

func build(t testing.TB, s ...Source) *Plan {
	t.Helper()
	p, err := Compile(s, toy)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func graph(incomplete bool, status ...Truth) map[string]any {
	nodes := make([]*Node, len(status))
	for i, s := range status {
		nodes[i] = &Node{ID: strconvID(i), Data: s}
	}
	b := &Node{ID: "b", Fields: map[string]any{"visited": nodes, "limit": 2}}
	if incomplete {
		b.Mark(Partial, "visited")
	}
	return map[string]any{"program": &Node{ID: "p", Fields: map[string]any{"blocks": []*Node{b}, "entry": b}}}
}
func strconvID(i int) string { return fmt.Sprintf("i%d", i) }
func facts(name string, args []any) Truth {
	switch name {
	case "active":
		return args[0].(*Node).Data.(Truth)
	case "contains":
		if slices.Contains(args[0].([]*Node), args[1].(*Node)) {
			return True
		}
		return False
	case "same":
		if args[0] == args[1] {
			return True
		}
		return False
	}
	return Unknown
}
func outcome(r Result) Truth {
	if len(r.Matches) > 0 {
		return True
	}
	if r.Unknown > 0 {
		return Unknown
	}
	return False
}
