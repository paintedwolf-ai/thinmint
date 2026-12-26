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
			got, detail, _ := answer(p, pair{Surface: "go", Rule: "T703"}, &pairCase{Expect: []string{tc.want}, files: files})
			if got != tc.want {
				t.Fatalf("expected %s, got %s (%s)", tc.want, got, detail)
			}
		})
	}
}
