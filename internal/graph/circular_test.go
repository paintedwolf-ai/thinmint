package graph

import (
	"strings"
	"testing"
)

func TestCollectionIdentity(t *testing.T) {
	type variant struct{ prod, body, alternative string }
	cases := map[string]variant{
		"go": {`package p
var catalog=map[string]int{"a":1}
func present(key string)bool{
 key=normalize(key)
 if key=="" {return false}
 if _,ok:=catalog[key];ok{return true}
 return false
}`, `package p
func TestItems(t *testing.T){for id:=range catalog {if !present(id){t.Fatal()}}}`, "map[string]int{}"},
		"py": {"catalog=['a']\ndef present(key):\n    return key in catalog\n", "from lib import catalog as labels, present\ndef test_items():\n    for id in labels:\n        assert present(id)\n", "['a']"},
		"rs": {`const catalog:[i32;1]=[2];
 fn present(key:i32)->bool{catalog.contains(&key)}
`, `#[test] fn items(){for id in catalog {assert!(present(id));}}`, "[2]"},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases[ext] = variant{`export const catalog=["a"];
export function present(key){return catalog.includes(key)}`, `import {catalog as labels,present} from "./lib";
test('items',()=>{for(const id of labels){expect(present(id)).toBe(true)}})`, `["a"]`}
	}
	for ext, c := range cases {
		t.Run(ext, func(t *testing.T) {
			for _, same := range []bool{true, false} {
				body := c.body
				if !same {
					body = strings.Replace(body, "in labels", "in "+c.alternative, 1)
					body = strings.Replace(body, "of labels", "of "+c.alternative, 1)
					body = strings.Replace(body, "in catalog", "in "+c.alternative, 1)
					body = strings.Replace(body, "range catalog", "range "+c.alternative, 1)
				}
				files := map[string]string{"lib." + ext: c.prod}
				switch ext {
				case "go":
					files["items_test.go"] = body
				case "py":
					files["test_items.py"] = body
				case "rs":
					files["lib.rs"] += body
				default:
					files["items.test."+ext] = body
				}
				ts := tests(t, files)
				if len(ts) != 1 || len(ts[0].Loops) != 1 || len(ts[0].Checks) != 1 {
					t.Fatalf("incomplete fixture: %+v", ts)
				}
				loop, op := ts[0].Loops[0], ts[0].Checks[0].Operands[0].Origin
				if op == nil || op.Membership == nil || op.Arguments[0] != loop.Element {
					t.Fatalf("missing lookup: %+v", op)
				}
				found := loop.Collection != nil && *loop.Collection == op.Membership.Collection
				if same != found {
					t.Errorf("same=%v, iteration=%+v lookup=%+v", same, loop.Collection, op.Membership)
				}
			}
		})
	}
}
