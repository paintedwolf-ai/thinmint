package lower

import "testing"

func TestElementCapture(t *testing.T) {
	for _, s := range []struct{ surface, suffix string }{{"js", "jsx"}, {"tsx", "tsx"}} {
		for _, tc := range []struct {
			expression string
			escapes    bool
		}{
			{"<Panel />", false},
			{"mount(<Panel />)", true},
			{"mount(<><><Panel/></></>)", true},
			{"mount(<main><Panel /></main>)", true},
			{"mount(<widgets.panel />)", true},
			{"mount(<panel />)", false},
			{"mount(<main action={Panel} />)", true},
		} {
			t.Run(s.surface+"/"+tc.expression, func(t *testing.T) {
				g := branchTest(t, s.surface, "a.test."+s.suffix, `import {test,expect} from "vitest";
import {mount,tick} from "ui";
test("capture", async ()=>{
 let writes = 0;
 function Panel() { writes = 1; return null; }
 const panel = Panel;
 const widgets = {panel};
 const result = `+tc.expression+`;
 const before = writes;
 await tick();
 expect(writes).toBe(before);
});`)
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("checks %v", g.Checks)
				}
				a, b := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
				if tc.escapes {
					if !a.Unknown && !b.Unknown {
						t.Errorf("escaped component may write: %v and %v", a, b)
					}
				} else if a.Unknown || b.Unknown || a != b || a.Raw != "0" {
					t.Errorf("uninvoked component changed state: %v and %v", a, b)
				}
			})
		}
	}
}

func TestElementEvaluation(t *testing.T) {
	for _, s := range []struct{ surface, suffix string }{{"js", "jsx"}, {"tsx", "tsx"}} {
		for _, tc := range []struct{ expression, want string }{
			{"<Page item={set(2)} />", "2"},
			{"<Page item={set(2)}>{set(3)}</Page>", "3"},
			{"<><Page item={set(2)}/>{set(3)}</>", "3"},
			{"Page({item:set(2)})", "4"},
		} {
			t.Run(s.surface+"/"+tc.expression, func(t *testing.T) {
				g := branchTest(t, s.surface, "a.test."+s.suffix, `import {test,expect} from "vitest";
test("order", ()=>{
 let value = 0;
 function set(x) { value = x; return x; }
 function Page(props) { value = 4; return null; }
 const item = `+tc.expression+`;
 expect(value).toBe(`+tc.want+`);
});`)
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("checks %v", g.Checks)
				}
				if got := g.Checks[0].Operands[0]; got.Unknown || got.Raw != tc.want {
					t.Errorf("got %v, want %s", got, tc.want)
				}
			})
		}
	}
}

func TestElementInvocation(t *testing.T) {
	for _, s := range []struct{ surface, suffix string }{{"js", "jsx"}, {"tsx", "tsx"}} {
		for _, tc := range []struct {
			call string
			ran  bool
		}{{"<Watch/>", false}, {"show(<Watch/>)", false}, {"Watch()", true}} {
			t.Run(s.surface+"/"+tc.call, func(t *testing.T) {
				g := branchTest(t, s.surface, "a.test."+s.suffix, `import {test,expect} from "vitest";
import {show} from "ui";
test("observed", ()=>{
 function Watch() { expect(true).toBe(true); return null; }
 const out = `+tc.call+`;
});`)
				if len(g.Paths) == 0 {
					t.Fatal("missing execution paths")
				}
				for _, p := range g.Paths {
					if (len(p.Checks) > 0) != tc.ran {
						t.Fatalf("path checks %v, want executed %t", p.Checks, tc.ran)
					}
				}
			})
		}
	}
}
