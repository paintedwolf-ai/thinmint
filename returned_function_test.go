package main

import (
	"strings"
	"testing"
)

// The factory does not change the state. The function it returns changes
// only the object that the helper can reach.
func TestCheckAfterCallingFactoryResult(t *testing.T) {
	for _, tc := range []struct {
		name, prodPath, testPath, prod, test, same, other string
	}{
		{"go", "warehouse.go", "warehouse_test.go", "package warehouse\nfunc count(n int)int{return n+1}\n", `package warehouse
import "testing"
type Box struct{ n int }
var shared = &Box{}
func mark(){shared.n = 2}
func choose()func(){return mark}
func TestRead(t *testing.T) {
    part := GIVEN
    part.n = 1
    choose()()
    if part.n == 1 { return }
    if count(1) != 2 { t.Fatal() }
}
`, "shared", "&Box{}"},
		{"py", "warehouse.py", "test_warehouse.py", "def count(n): return n+1\n", `from warehouse import count
class Box: pass
shared = Box()
def mark(): shared.part.n = 2
def choose(): return mark
def test_read():
    part = Box()
    part.n = 1
    shared.part = GIVEN
    action = choose()
    action()
    if part.n == 1: return
    assert count(1) == 2
`, "part", "Box()"},
	} {
		for _, linked := range []bool{true, false} {
			given := tc.same
			if !linked {
				given = tc.other
			}
			t.Run(tc.name+"/"+given, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{tc.prodPath: tc.prod, tc.testPath: strings.ReplaceAll(tc.test, "GIVEN", given)})
				if rep.Run.Tests != 1 || rep.Run.Checks != 1 || rep.Run.Unresolved != 0 {
					t.Fatalf("unexpected scan: %+v", rep.Run)
				}
				found := map[string]bool{}
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						found[f.Rule.ID] = true
					}
				}
				for _, rule := range []string{"T409", "T702"} {
					if found[rule] == linked {
						t.Errorf("got %s=%v for linked=%v: %+v", rule, found[rule], linked, rep.Groups)
					}
				}
			})
		}
	}
}
