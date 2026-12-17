package graph

import (
	"slices"
	"testing"
)

func TestImportedAssertionResolution(t *testing.T) {
	const helper = `package guard
import "testing"
func Verify(tb testing.TB, value int) {
 tb.Helper()
 if value != 42 {tb.Fatalf("unexpected %d",value)}
}`
	for _, c := range []struct {
		name, setup string
		extra       map[string]string
		ok          bool
	}{
		{"alias", "", nil, true},
		{"shadow", "alias := replacement();", nil, false},
		{"nested", "", map[string]string{"guard/go.mod": "module unrelated"}, false},
		{"ambiguous", "", map[string]string{"guard/second.go": helper}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			idx := &Index{}
			files := map[string]string{"go.mod": "module example.test/app\n", "guard/guard.go": helper, "app_test.go": `package app
import alias "example.test/app/guard"
func TestResult(t *testing.T){` + c.setup + `alias.Verify(t, 8)}
`}
			for k, v := range c.extra {
				files[k] = v
			}
			for k, v := range files {
				if err := idx.Add(k, []byte(v)); err != nil {
					t.Fatal(err)
				}
			}
			tests := idx.Lowerer(nil)("app_test.go")
			if len(tests) != 1 {
				t.Fatal(tests)
			}
			u := tests[0]
			if !c.ok {
				if !u.Incomplete() || len(u.Checks) != 0 {
					t.Fatalf("ambiguous assertion inlined: %+v", u)
				}
				return
			}
			if u.Incomplete() || len(u.Checks) != 1 || u.Checks[0].Operands[0].Raw != "8" || u.Checks[0].Operands[1].Raw != "42" || u.Checks[0].Path != "guard/guard.go" || u.Operations[0].Production || !slices.Contains(u.Dependencies, "go.mod") {
				t.Fatalf("lost guard contract: %+v", u)
			}
		})
	}
}
