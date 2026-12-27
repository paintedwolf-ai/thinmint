package lower

import "testing"

func TestDefinedListContents(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "rows.test." + ext
		for _, tc := range []struct{ name, actual, check, kind string }{
			{"contents", "load()", "toEqual(['a', 'b'])", "predicate"},
			{"strict", "load()", "toStrictEqual(['a', 'b'])", "equal"},
			{"scalar kinds", "[true, 3]", "toEqual([true, 3])", "predicate"},
			{"negative", "load()", "not.toEqual(['a', 'b'])", "condition"},
			{"empty", "load()", "toEqual([])", "condition"},
			{"missing", "load()", "toEqual(['a', , 'b'])", "condition"},
			{"undefined", "load()", "toEqual(['a', undefined])", "condition"},
			{"null", "load()", "toEqual(['a', null])", "condition"},
			{"spread", "load()", "toEqual([...['a']])", "condition"},
			{"nested", "load()", "toEqual([['a']])", "condition"},
			{"matcher", "load()", "toEqual([expect.any(String)])", "condition"},
			{"unknown", "other()", "toEqual(['a', 'b'])", "condition"},
			{"sparse receiver", "['a', , 'b']", "toEqual(['a', 'b'])", "condition"},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				test := lowerFiles(t, map[string]string{
					"prod." + ext: "export function load() { return ['a', 'b']; }",
					path:          `import { load } from "./prod"; test("items", () => { expect(` + tc.actual + ")." + tc.check + "; });",
				}, path)
				if len(test.Checks) != 1 {
					t.Fatalf("got %d checks", len(test.Checks))
				}
				c := test.Checks[0]
				if c.Kind != tc.kind || c.Kind == "predicate" && len(c.Operands) != 2 {
					t.Errorf("got %s with %d operands, want %s", c.Kind, len(c.Operands), tc.kind)
				}
			})
		}
	}
}
