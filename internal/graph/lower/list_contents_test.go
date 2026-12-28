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

func TestNestedLiteralMutationRenewsOuterHolder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		source     string
		wantWriter string
	}{
		{
			name:       "unmutated nested literal stays known",
			source:     "def test_nested():\n    inner = [1]\n    outer = [inner]\n    assert outer == [[1]]\n",
			wantWriter: "",
		},
		{
			name:       "mutated unrelated sibling container preserves outer holder",
			source:     "def test_nested():\n    inner = [1]\n    sibling = [9]\n    outer = [inner]\n    sibling.append(2)\n    assert outer == [[1]]\n",
			wantWriter: "",
		},
		{
			name:       "mutated inner literal renews outer holder",
			source:     "def test_nested():\n    inner = [1]\n    outer = [inner]\n    inner.append(2)\n    assert outer == [[1]]\n",
			wantWriter: "inner.append",
		},
		{
			name:       "mutated deep leaf renews enclosing literal chain",
			source:     "def test_nested():\n    leaf = [1]\n    mid = [leaf]\n    outer = [mid]\n    leaf.append(2)\n    assert outer == [[[1]]]\n",
			wantWriter: "leaf.append",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := lowerFiles(t, map[string]string{"test_nested.py": tc.source}, "test_nested.py")
			if len(got.Checks) != 1 || len(got.Checks[0].Operands) != 2 {
				t.Fatalf("got %d checks", len(got.Checks))
			}
			v := got.Checks[0].Operands[0]
			if tc.wantWriter != "" {
				if !v.Unknown || v.PossibleWriter == nil || v.PossibleWriter.Name != tc.wantWriter {
					t.Errorf("expected outer holder renewed by %s, got unknown=%t writer=%+v", tc.wantWriter, v.Unknown, v.PossibleWriter)
				}
			} else {
				if v.Unknown || v.PossibleWriter != nil {
					t.Errorf("expected unmutated nested literal to stay known, got unknown=%t writer=%+v", v.Unknown, v.PossibleWriter)
				}
			}
		})
	}
}
