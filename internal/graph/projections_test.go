package graph

import "testing"

func TestProjectionChainFollowsSelectedValue(t *testing.T) {
	cases := map[string]string{
		"a_test.go": `package test
func TestCase(t *testing.T){ if load().items[key()].parent!=want { t.Fatal() } }`,
		"test_a.py": "def test_case():\n assert load().items[key()].parent is wanted()",
		"lib.rs":    `#[test] fn case(){assert_eq!(load().items[key()].parent,want);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["a.test."+ext] = `it("case",()=>{expect(load().items[key()].parent).toBe(want)})`
	}
	for path, code := range cases {
		x := one(t, path, code)
		if len(x.Checks) != 1 || len(x.Checks[0].Operands) == 0 {
			t.Fatalf("%s missing comparison %v", path, x.Reasons)
		}
		field := x.Checks[0].Operands[0]
		index := ProjectionBase(field)
		items := ProjectionBase(index)
		result := ProjectionBase(items)
		if result == nil || result.Name != "load" || items.Name != "items" || field.Name != "parent" || index.Args[1].Name != "key" || ProjectionBase(result) != nil {
			t.Errorf("%s field=%+v index=%+v items=%+v result=%+v", path, field, index, items, result)
		}
	}
}

func TestObjectBindingPreservesSingleEvaluation(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "a.test." + ext
		x := one(t, path, `it("pair",()=>{
			const {left,right: rhs}=read();
			expect(left[0].label).toBe("name");
			expect(rhs).toBe(3);
		})`)
		if x.Incomplete() || x.HasWrites || len(x.Operations) != 1 || len(x.Checks) != 2 {
			t.Fatalf("%s %+v", ext, x)
		}
		left := ProjectionBase(ProjectionBase(x.Checks[0].Operands[0]))
		right := x.Checks[1].Operands[0]
		source := x.Operations[0].Results[0]
		if left == nil || left.Name != "left" || right.Name != "right" || ProjectionBase(left) != source || ProjectionBase(right) != source {
			t.Errorf("%s lost object identity %v %v", ext, left, right)
		}
		for _, pattern := range []string{"{left = fallback()}", "{[key()]: left}", "{...left}", "{inner:{left}}"} {
			y := one(t, path, `it("pair",()=>{const `+pattern+`=read();expect(left).toBe(3)})`)
			if !y.Incomplete() {
				t.Errorf("%s %s resolved unsupported binding", ext, pattern)
			}
		}
	}
}
