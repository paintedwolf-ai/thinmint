package conformance_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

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
import ("testing";"github.com/paintedwolf-ai/thinmint/internal/graph")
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

func TestRowCallbackArguments(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, typed := range []bool{false, true} {
			if typed && ext == "js" {
				continue
			}
			name, param, imports := ext, "ctx", ""
			if typed {
				name += "/typed"
				param += ": TestContext"
				imports = ", type TestContext"
			}
			t.Run(name, func(t *testing.T) {
				observe := func(registration string) *graph.Test {
					return lowered(t, map[string]string{"rates.test." + ext: "import { test, expect" + imports + " } from 'vitest';\ntest." + registration + "('runs', (item, " + param + ") => expect(item).toEqual(ctx))"})
				}
				actual := func(g *graph.Test) *graph.Value {
					t.Helper()
					if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
						t.Fatal("missing comparison")
					}
					return g.Checks[0].Operands[1]
				}
				for _, rows := range []string{"[[1]]", "[{rate:1}]"} {
					missing := observe("each(" + rows + ")")
					if v := actual(missing); v.AlwaysTruthy() || len(missing.Unknowns) == 0 {
						t.Errorf("each(%s) supplied a context or lost the missing input", rows)
					}
					whole := observe("for(" + rows + ")")
					if !actual(whole).TruthByConstruction() || len(whole.Unknowns) != 0 {
						t.Errorf("for(%s) lost the context after the row", rows)
					}
				}
				g := observe("each([[1, false]])")
				if len(g.Parameters) != 2 || actual(g) != g.Parameters[1].Value || actual(g).Raw != "false" {
					t.Error("the second operand must be the supplied false cell")
				}
			})
		}
	}
}
