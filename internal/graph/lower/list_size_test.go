package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestListSizeBounds(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "size.test." + ext
		for _, tc := range []struct {
			name, build, expression, bound string
			size, ordered                  bool
		}{
			{"literal", "const xs = [1, 2];", "xs.length", "0", true, true},
			{"call", "const xs = make();", "xs.length", "0", true, true},
			{"custom", "const xs = {length: 2};", "xs.length", "0", false, false},
			{"getter", "const xs = {get length(){ return elsewhere(); }};", "xs.length", "0", false, false},
			{"other", "const xs = [1, 2];", "xs.count", "0", false, false},
			{"ascii", "const xs = 'ok';", "xs.length", "0", true, false},
			{"utf16", "const xs = '🐳';", "xs.length", "0", false, false},
			{"unknown", "const xs = elsewhere();", "xs.length", "0", false, false},
			{"changed", "const xs = make(); xs.length = 1;", "xs.length", "0", false, false},
			{"alias index", "const xs = make(); const ys = xs; ys[elsewhere()] = 9;", "xs.length", "0", false, false},
			{"alias call", "const xs = make(); const ys = xs; elsewhere(ys);", "xs.length", "0", false, false},
			{"spread", "const xs = [...[1, 2]];", "xs.length", "0", true, true},
			{"bigint", "const xs = make();", "xs.length", "0n", true, false},
			{"not a number", "const xs = make();", "xs.length", "NaN", true, false},
			{"non-total subject", "const xs = NaN;", "xs", "0", false, false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				test := lowerFiles(t, map[string]string{
					"prod." + ext: "export function make() { return [1, 2]; }",
					path:          `import { make } from "./prod"; test("read", () => { ` + tc.build + " expect(" + tc.expression + ").toBeGreaterThanOrEqual(" + tc.bound + "); });",
				}, path)
				if len(test.Checks) != 1 || len(test.Checks[0].Operands) != 2 {
					t.Fatal("need both sides of one comparison")
				}
				c := test.Checks[0]
				if size := graph.SizeOf(c.Operands[0]); (size != nil) != tc.size || size != nil && size.Kind != "collection" && size.Kind != "text" && size.Origin == nil {
					t.Errorf("expected size %t, got %+v", tc.size, size)
				}
				if (c.Kind == "ge") != tc.ordered || !tc.ordered && c.Kind != "condition" {
					t.Errorf("expected ordered %t, got %s", tc.ordered, c.Kind)
				}
			})
		}
	}
}
