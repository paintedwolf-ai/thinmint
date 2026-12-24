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
			got, detail, r := answer(plan, pair{Surface: "go", Rule: "T408"}, &pairCase{Expect: []string{tc.want}, files: files})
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
