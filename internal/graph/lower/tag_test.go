package lower

import "testing"

func TestTypeTag(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "tags.test." + ext
		for _, tc := range []struct{ name, actual, check, kind, variant string }{
			{"operator", "typeof load()", "toBe('string')", "type", ""},
			{"negative", "typeof load()", "not.toBe('number')", "type", "negated"},
			{"matcher", "load()", "toBeTypeOf('boolean')", "type", ""},
			{"negative matcher", "load()", "not.toBeTypeOf('string')", "type", "negated"},
			{"member", "tools.typeof(load())", "toBe('string')", "identity", "same_value"},
			{"different spelling", "typeof load()", "toBe('String')", "condition", ""},
			{"unresolved tag", "typeof load()", "toBe(tag)", "condition", ""},
			{"null", "typeof null", "toBe('object')", "condition", ""},
			{"negative null", "typeof null", "not.toBe('object')", "condition", "negated"},
			{"array", "typeof []", "toBe('object')", "condition", ""},
			{"negative array", "typeof []", "not.toBe('object')", "condition", "negated"},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				test := lowerFiles(t, map[string]string{
					"prod." + ext: "export function load(){return 'ok'}",
					path:          `import { test,expect } from 'vitest'; import { load } from './prod'; test("tag",()=>{expect(` + tc.actual + ")." + tc.check + ";});",
				}, path)
				if len(test.Checks) != 1 {
					t.Fatalf("got %d checks", len(test.Checks))
				}
				c := test.Checks[0]
				if c.Kind != tc.kind || c.Variant != tc.variant {
					t.Fatalf("got %s %s, want %s %s", c.Kind, c.Variant, tc.kind, tc.variant)
				}
				if c.Kind == "identity" && (len(c.Operands) != 2 || c.Operands[0].Raw != tc.actual) {
					t.Error("identity must compare the member call result")
				}
				if c.Kind == "type" && (len(c.Operands) != 2 || c.Operands[0].Raw != "load()") {
					t.Error("type check must constrain the call result")
				}
			})
		}
	}
}
