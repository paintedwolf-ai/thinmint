package conformance_test

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
)

func TestZZ(t *testing.T) {
	plan := *pairPlan(t)
	const head = "package shop\n\nimport \"testing\"\n\nfunc known(t *testing.T) {\n\tif total(2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n\nfunc quiet(t *testing.T) { t.Log(1) }\n\ntype row struct{ run func(*testing.T); in int }\n\n"
	call := "for _, c := range []row{{run: %s}} {\n\t\tc.run(t)\n\t}"
	for _, c := range []struct{ name, body string }{
		{"runs only, handle to row", "total(1)\n\t" + fmt.Sprintf(call, "quiet")},
		{"runs only, handle to row that checks", "total(1)\n\t" + fmt.Sprintf(call, "known")},
		{"runs only, quiet", "total(1)\n\tquiet(t)"},
		{"runs only", "total(1)"},
		{"runs only, handle to unread field", "total(1)\n\tr := load()\n\tr.run(t)"},
		{"runs only, handle to undeclared", "total(1)\n\tmissing(t)"},
		{"runs only, method of interface", "total(1)\n\tvar s stepper = steps{}\n\ts.step(t)"},
		{"idle closure, handle to row", "f := func() { if total(1) != 2 { t.Fatal() } }\n\t_ = f\n\t" + fmt.Sprintf(call, "quiet")},
		{"closure in row", "f := func(t *testing.T) { if total(1) != 2 { t.Fatal() } }\n\t" + fmt.Sprintf(call, "f")},
		{"closure in row, in a variable", "f := func(t *testing.T) { if total(1) != 2 { t.Fatal() } }\n\trows := []row{{run: f}, {in: total(1)}}\n\tfor _, c := range rows {\n\t\tc.run(t)\n\t}"},
		{"check after return, handle to row", fmt.Sprintf(call, "quiet") + "\n\tif total(1) > 0 {\n\t\treturn\n\t}\n\tif total(1) != 2 {\n\t\tt.Fatal()\n\t}"},
		{"same on both sides, handle to row", fmt.Sprintf(call, "quiet") + "\n\tx := total(1)\n\tif x != x {\n\t\tt.Fatal()\n\t}"},
		{"same on both sides", "x := total(1)\n\tif x != x {\n\t\tt.Fatal()\n\t}"},
		{"literal, handle to row", fmt.Sprintf(call, "quiet") + "\n\tif 1 != 1 {\n\t\tt.Fatal()\n\t}"},
	} {
		inner := "t.Run(\"one\", func(t *testing.T) {\n\t" + c.body + "\n\t})"
		for place, body := range map[string]string{"sub": inner, "top": c.body,
			"rows": "cases := []row{{in: total(3)}}\n\tfor _, tc := range cases {\n\t\t_ = tc\n\t\t" + inner + "\n\t}"} {
			target := "shop_test.go::TestIt"
			if place != "top" {
				target += "/one"
			}
			files := map[string]string{"go.mod": "module example.com/shop\n\ngo 1.22\n", "shop.go": "package shop\n\nfunc total(n int) int { return n + 1 }\n", "shop_test.go": head + "type stepper interface{ step(*testing.T) }\n\ntype steps struct{}\n\nfunc (steps) step(t *testing.T) { known(t) }\n\nfunc load() row { return row{run: known} }\n\nfunc TestIt(t *testing.T) {\n\t" + body + "\n}\n"}
			ask := func() (line, why string) {
				for _, rule := range []string{"T404", "T405", "T406", "T408", "T409", "T702"} {
					got := "?"
					for _, want := range []string{"clear", "match", "unknown"} {
						g, _, r := answer(plan, pair{Surface: "go", Rule: rule, Target: target}, &pairCase{Expect: []string{want}, files: files})
						if g == want {
							got = g
						} else if got == "?" {
							got = "?" + g
						}
						why = r.reasons()
					}
					line += " " + rule + "=" + got
				}
				return line, why
			}
			lower.WithGaps = false
			was, _ := ask()
			lower.WithGaps = true
			line, why := ask()
			mark := " "
			if was != line {
				mark = "*"
			}
			t.Errorf("ZZ%s %-40s %-5s%s [%s] was%s", mark, c.name, place, line, why, was)
		}
	}
}
