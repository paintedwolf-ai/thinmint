package conformance_test

import "testing"

func TestRowProjectionEvidence(t *testing.T) {
	p := *pairPlan(t)
	for _, tc := range []struct{ name, body, want string }{
		{"value", `if row.value!="ok"{ t.Fatal() }`, "clear"},
		{"sibling", `if row.label==""{ t.Fatal() }`, "unknown"},
		{"size only", `if len(row.value)!=2{ t.Fatal() }`, "unknown"},
		{"first only", `if row.value!="ok"{ t.Fatal() };break`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.go": `package p
func compute(x int) string { return "ok" }`,
				"a_test.go": `package p
import "testing"
type Row struct { value, label string }
func TestResult(t *testing.T) {
	got:=compute(1)
	if len(got)!=2{ t.Fatal() }
	for _,row:=range []Row{{value:"ok",label:"A"},{value:got,label:"B"}}{
		` + tc.body + `
	}
}`,
			}
			got, detail, _ := answer(p, pair{Surface: "go", Rule: "T703"}, &pairCase{Expect: tc.want, files: files})
			if got != tc.want {
				t.Fatalf("expected %s, got %s (%s)", tc.want, got, detail)
			}
		})
	}
}

func TestArrayTableSecondPositionalOperandLowering(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r, err := readCore(map[string]string{
				"prod." + ext: "export function compute(n) { return n + 1 }",
				"pair.test." + ext: `import {test, expect} from 'vitest'
import {compute} from './prod'
test.each([[1, 2], [3, 4]])('pair', (x, y) => {
  expect(compute(x)).toBe(y)
})
`,
			})
			if err != nil {
				t.Fatal(err)
			}
			all := r.all()
			if len(all) != 2 {
				t.Fatalf("got %d lowered tests, want 2", len(all))
			}
			want := [][2]string{{"1", "2"}, {"3", "4"}}
			for i, g := range all {
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("row %d: failed=%t checks=%d", i, g.Failed(), len(g.Checks))
				}
				first := g.Checks[0].Operands[0]
				second := g.Checks[0].Operands[1]
				if first.Origin == nil || first.Origin.Name != "compute" || len(first.Origin.Arguments) != 1 || first.Origin.Arguments[0].Raw != want[i][0] {
					t.Errorf("row %d: first positional arg = %+v, want compute(%s)", i, first.Origin, want[i][0])
				}
				if second.Unknown || second.Raw != want[i][1] {
					t.Errorf("row %d: second positional operand = (kind=%q raw=%q unknown=%t), want %s", i, second.Kind, second.Raw, second.Unknown, want[i][1])
				}
			}
		})
	}
}
