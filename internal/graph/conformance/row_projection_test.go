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

func TestIndirectTableInputs(t *testing.T) {
	p := *pairPlan(t)
	const path = "test_rates.py"
	for _, tc := range []struct {
		option string
		direct bool
	}{
		{"", true}, {", False", true}, {", indirect=False", true},
		{", indirect=True", false}, {", ['x']", false},
		{", indirect=['x']", false}, {", indirect=('x',)", false},
		{", indirect=names", false}, {", indirect=load()", false},
	} {
		t.Run(tc.option, func(t *testing.T) {
			source := `import pytest
names = ['x']
@pytest.fixture
def x(request): return False
@pytest.fixture
def y(request): return request.param
@pytest.mark.parametrize('x,y', [(True,7), (True,8)]` + tc.option + `)
def test_x(x,y): assert x
@pytest.mark.parametrize('z',[1,2])
def test_peer(z): assert z == 1
`
			want, count := "unknown", 3
			if tc.direct {
				want, count = "clear", 4
			}
			files := map[string]string{path: source}
			got, detail, r := answer(p, pair{Surface: "py", Rule: "T405"}, &pairCase{Expect: want, files: files})
			if got != want || r == nil || len(r.tests[path]) != count {
				t.Fatalf("expected %s with %d cases, got %s (%s)", want, count, got, detail)
			}
			for i, g := range r.tests[path] {
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
					t.Fatalf("%s lost its check", g.Name)
				}
				v := g.Checks[0].Operands[0]
				if i >= count-2 {
					if len(g.Parameters) != 1 || v.Raw != []string{"1", "2"}[i-count+2] {
						t.Errorf("%s lost its independent input", g.Name)
					}
				} else if tc.direct {
					if len(g.Parameters) != 2 || v.Kind != "bool" || v.Raw != "true" {
						t.Errorf("%s lost direct bindings", g.Name)
					}
				} else if len(g.Parameters) != 0 || v.Kind == "bool" || len(g.Unknowns) == 0 {
					t.Errorf("%s fixture result was treated as a direct cell", g.Name)
				}
			}
		})
	}
}
