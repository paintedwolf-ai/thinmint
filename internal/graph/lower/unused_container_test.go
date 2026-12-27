package lower_test

import "testing"

func TestLocalCallbackReach(t *testing.T) {
	for _, lang := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body string
			run, known bool
		}{
			{"local", "", false, true},
			{"member", "events.change(1)", true, true},
			{"capture and call", "const invoke=()=>events.change(1); invoke()", true, true},
			{"handed over", "publish(events)", false, false},
			{"nested", "publish({events})", false, false},
			{"captured", "publish(()=>events.change(1))", false, false},
			{"aliased", "const alias=events; publish(alias)", false, false},
			{"saved", "later=events", false, false},
			{"member passed", "publish(events.change)", false, false},
			{"destructured", "const {change}=events; publish(change)", false, false},
			{"conditional", "if (enabled()) publish(events)", false, false},
		} {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				tests := lowerSource(t, map[string]string{"stock.test." + lang: `import {expect,test} from "vitest";
import {enabled,publish} from "vendor";
let later;
test("changes",()=>{
  const events={change(v){expect(v).toBe(1)}};
  ` + tc.body + `;
});`})
				if len(tests) != 1 || len(tests[0].Checks) != 1 {
					t.Fatal("the callback check must be present even when not reached")
				}
				g := tests[0]
				if ran, known := g.OnModeledPath(g.Checks[0]); ran != tc.run || known != tc.known {
					t.Errorf("reached %t (known %t), want %t (known %t), gaps %v", ran, known, tc.run, tc.known, g.Reasons)
				}
			})
		}
	}
}
