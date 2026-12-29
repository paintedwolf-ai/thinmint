package conformance_test

import "testing"

func TestGoExampleOutputContract(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	for _, tc := range []struct {
		name, comparison, output, want string
	}{
		{"discarded beside output", `reflect.DeepEqual(v, "ok")`, "// Output: ok", "match"},
		{"guard affects output", `if !reflect.DeepEqual(v, "ok") { fmt.Println("bad") }`, "// Output: ok", "clear"},
		{"deferred guard", `defer func() { if !reflect.DeepEqual(v, "ok") { fmt.Println("bad") } }()`, "// Unordered output: ok", "clear"},
		{"no output contract", `reflect.DeepEqual(v, "ok")`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"go.mod":    "module example.com/sample\n",
				"sample.go": "package sample\nfunc Work() string { return \"ok\" }\n",
				"sample_test.go": `package sample

import (
	"fmt"
	"reflect"
)

func ExampleWork() {
	v := Work()
	` + tc.comparison + `
	fmt.Println(v)
	` + tc.output + `
}
`,
			}
			if tc.output == "" {
				r, err := readCore(files)
				if err != nil {
					t.Fatal(err)
				}
				if got := len(r.tests["sample_test.go"]); got != 0 {
					t.Fatalf("got %d runnable tests, want none", got)
				}
				return
			}
			got, detail, r := answer(plan, pair{Surface: "go", Rule: "T408"}, &pairCase{Expect: tc.want, files: files})
			if got != tc.want || r == nil || len(r.tests["sample_test.go"]) != 1 {
				t.Fatalf("got %s, want %s with one example: %s [%s]", got, tc.want, detail, r.reasons())
			}
			test := r.tests["sample_test.go"][0]
			output, discarded := 0, 0
			for _, check := range test.Checks {
				if check.Kind == "inert" {
					discarded++
				}
				if check.Kind == "condition" && check.Fatal && check.Span == test.Span {
					output++
				}
			}
			if output != 1 || (discarded > 0) != (tc.want == "match") {
				t.Errorf("got %d output checks and %d discarded comparisons", output, discarded)
			}
		})
	}
}

func TestGoExampleSubtestOwnership(t *testing.T) {
	const example = "func ExampleCompute() { t := &testing.T{}"
	for _, tc := range []struct {
		parent, start, output string
		supplied              bool
	}{
		{"ExampleCompute", example, "", false},
		{"ExampleCompute", example, "// Output: 2", false},
		{"TestCompute", "func TestCompute(t *testing.T) {", "// Output: 2", true},
	} {
		t.Run(tc.parent+tc.output, func(t *testing.T) {
			r, err := readCore(map[string]string{
				"calc.go": "package calc\nfunc Compute(n int) int { return n + 1 }",
				"calc_test.go": `package calc
import ("fmt"; "testing")
` + tc.start + `
 t.Run("one", func(t *testing.T) {
  if Compute(1) != 2 { t.Fatal("wrong result") }
 })
 fmt.Println(Compute(1))
 ` + tc.output + `
}`,
			})
			if err != nil {
				t.Fatal(err)
			}
			tests := r.tests["calc_test.go"]
			if tc.output == "" {
				if len(tests) != 0 {
					t.Fatalf("example without output registered %d tests", len(tests))
				}
				return
			}
			if len(tests) != 2 || tests[0].Name != tc.parent || tests[1].Name != tc.parent+"/one" {
				t.Fatalf("want parent and child, got %v", tests)
			}
			parent, child := tests[0], tests[1]
			outputs := 0
			for _, c := range parent.Checks {
				reached, known := parent.OnModeledPath(c)
				if c.Span == parent.Span && c.Kind == "condition" && c.Fatal {
					outputs++
					if !known || !reached {
						t.Error("the declared output check must be reached")
					}
				} else if reached {
					t.Error("callback check supplied a path in the parent")
				}
			}
			if (tc.supplied && outputs != 0) || (!tc.supplied && outputs != 1) {
				t.Errorf("got %d declaration output checks", outputs)
			}
			if len(child.Checks) != 1 || child.Checks[0].Kind != "equal" {
				t.Fatalf("lost child comparison: %v", child.Checks)
			}
			reached, known := child.OnModeledPath(child.Checks[0])
			if known != tc.supplied || reached != tc.supplied || child.Incomplete() == tc.supplied {
				t.Errorf("child reached=%v known=%v incomplete=%v", reached, known, child.Incomplete())
			}
		})
	}
}
