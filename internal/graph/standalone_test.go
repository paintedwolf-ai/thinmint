package graph

import (
	"fmt"
	"testing"
)

func TestPythonAssertionRoles(t *testing.T) {
	for _, c := range []struct{ imports, call, kind string }{
		{"import numpy as np", "np.testing.assert_array_equal(got,want,err_msg='label')", "array_equal"},
		{"from numpy.testing import assert_equal as same", "same(got,want)", "numpy_equal"},
		{"import numpy.testing as verify", "verify.assert_allclose(got,want,rtol=0.3)", "allclose"},
		{"from numpy import testing as verify", "verify.assert_equal(got,want)", "numpy_equal"},
	} {
		u := one(t, "test_array.py", c.imports+"\ndef test_values():\n    "+c.call+"\n")
		if len(u.Checks) != 1 || u.Checks[0].Kind != c.kind || len(u.Checks[0].Operands) != 2 || u.Checks[0].Operands[0].Raw != "got" || u.Checks[0].Operands[1].Raw != "want" {
			t.Errorf("wrong operands for %s: %+v", c.call, u)
		}
	}
	for _, src := range []string{"from other import assert_equal as verify\ndef test_value():\n verify(got,want)", "from numpy.testing import assert_equal as verify\ndef test_value(verify):\n verify(got,want)", "from numpy.testing import assert_equal as verify\ndef test_value():\n verify=other\n verify(got,want)"} {
		u := one(t, "test_array.py", src)
		if len(u.Checks) > 0 || !u.Incomplete() {
			t.Fatal(u)
		}
	}
	u := one(t, "test_sample.py", "def test_range():\n assert 1 < once() <= 3\n")
	if len(u.Operations) != 1 || len(u.Checks) != 2 || u.Checks[0].Kind != "lt" || u.Checks[1].Kind != "le" || u.Checks[0].Operands[1] != u.Checks[1].Operands[0] {
		t.Fatal(u)
	}
}
func TestGoHandleBinding(t *testing.T) {
	for _, p := range []string{"assert", "require"} {
		src := fmt.Sprintf(`package q
import (
 "testing"
 verify "github.com/stretchr/testify/%s"
)
func guard(tb testing.TB, expected, actual int){tb.Helper();verify.Equal(tb,expected,actual,"msg")}
func TestValue(ctx *testing.T){guard(ctx,42,compute())}`, p)
		u := one(t, "main_test.go", src)
		if len(u.Checks) != 1 {
			t.Fatal(u)
		}
		c := u.Checks[0]
		if c.Fatal != (p == "require") || c.CallSite.Line != 7 || c.Line != 6 || len(c.Operands) != 2 || c.Operands[0].Name != "compute" || c.Operands[1].Raw != "42" {
			t.Fatalf("%+v", c)
		}
	}
	for _, body := range []string{"verify:=fake();verify.Equal(ctx,1,2)", "ctx=other;verify.Equal(ctx,1,2)", "verify.Equal(other,1,2)"} {
		u := one(t, "q_test.go", `package q
import verify "github.com/stretchr/testify/assert"
func TestA(ctx *testing.T){`+body+"}")
		if len(u.Checks) != 0 || !u.Incomplete() {
			t.Fatal(u)
		}
	}
	for _, c := range []struct {
		method     string
		pathChecks int
		idle       bool
	}{{"Error", 1, false}, {"Fatal", 0, true}} {
		u := one(t, "q_test.go", `package q
func TestA(ctx *testing.T){ctx.`+c.method+`("failed");if got!=2{ctx.Fatal()};return}`)
		if len(u.Paths) != 1 || u.IsPathSuccessful(u.Paths[0]) || len(u.Paths[0].Checks) != c.pathChecks || len(u.Checks) != 1 || u.IsIdle(u.Checks[0]) != c.idle {
			t.Fatal(u)
		}
	}
}
func TestRustDirectForwarding(t *testing.T) {
	src := `macro_rules! compare { ($x:expr, $y:expr) => { assert_eq!($x, $y); }; }
#[test] fn t(){compare!(f(1,2), 3);assert!(matches!(item, Ok(_)));assert!(matches!(second, Some(4)));}`
	u := one(t, "lib.rs", src)
	if len(u.Checks) != 3 {
		t.Fatalf("%+v", u)
	}
	c := u.Checks[0]
	if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" || u.Checks[1].Variant != "Ok" || len(u.Checks[1].Operands) != 1 || u.Checks[2].Variant != "Some" || len(u.Checks[2].Operands) != 2 {
		t.Fatalf("%+v %+v %+v", c, u.Checks[1], u.Checks[2])
	}
	for _, rule := range []string{"($x:expr,$y:expr)=>{assert_eq!($x,$x)}", "($x:expr,$y:expr)=>{assert_eq!($x,$y)};()=>{}", "($x:expr,$y:expr)=>{assert_eq!($x+1,$y)}"} {
		u := one(t, "lib.rs", "macro_rules! compare {"+rule+"}\n#[test] fn t(){compare!(a,b);}")
		if !u.Incomplete() || len(u.Checks) != 0 {
			t.Fatal(u)
		}
	}
}

func TestTableHandlesAndOpaqueManager(t *testing.T) {
	rows := tests(t, map[string]string{"q_test.go": `package q
import check "github.com/stretchr/testify/assert"
func TestRows(parent *testing.T){
 for _,tc:=range []struct{name string;want int}{{name:"a",want:2},{name:"b",want:4}}{
  parent.Run(tc.name,func(sub *testing.T){check.Equal(sub,tc.want,compute())})
 }
}`})
	var wants string
	for _, u := range rows {
		if len(u.Checks) > 0 {
			wants += u.Checks[0].Operands[1].Raw
		}
	}
	if wants != "24" {
		t.Fatalf("lost subtest bindings %q", wants)
	}
	// An opaque manager is a construct unknown: paths exist, but every path
	// through it is unknown from the manager onward and never successful.
	py := one(t, "test_array.py", "from numpy.testing import assert_equal\ndef test_values():\n with elements() as rows:\n  for row in rows:\n   assert_equal(row, 1)\n")
	if !py.Incomplete() || py.Widest() != ConstructExtent || len(py.Paths) == 0 || len(py.Checks) != 1 {
		t.Fatal(py)
	}
	for _, p := range py.Paths {
		if !p.Construct || !p.Unknown || p.IsSuccessful() {
			t.Fatalf("path escaped the manager: %+v", p)
		}
	}
}

func TestReturningHelperPropagatesOnlyActiveHandle(t *testing.T) {
	for _, arg := range []string{"active", "other"} {
		u := one(t, "q_test.go", `package q
import "testing"
func expect(tb testing.TB,n int){tb.Helper();if n!=3{tb.Fatal()}}
func load(label string,h *testing.T) int {expect(h,read());return 2}
func TestA(active *testing.T){v:=load("key",`+arg+`);if v!=2{active.Fatal()}}`)
		if (len(u.Checks) == 2) != (arg == "active") || u.Incomplete() != (arg == "other") {
			t.Fatalf("%s: %+v", arg, u)
		}
	}
}

func TestGoHelperSuccessPredicate(t *testing.T) {
	const pre = `package q
import "testing"
func ensure(_ testing.TB, condition bool){if !condition{panic("bad")}}
func verify(tb testing.TB,err error,info ...any){tb.Helper();if err==nil{return};msg:=format(info...);tb.Fatalf("%s",msg)}
func TestA(t *testing.T){ensure(t,ok());verify(t,run());verify(t,send(),"label")}`
	u := one(t, "q_test.go", pre)
	if len(u.Checks) != 3 || u.Checks[0].Operands[0].Name != "ok" || u.Checks[1].Kind != "equal" || u.Checks[2].Operands[0].Name != "send" {
		t.Fatalf("%+v", u)
	}
	u = one(t, "q_test.go", pre+"\nfunc panic(s string){}")
	if len(u.Checks) != 2 || !u.Incomplete() {
		t.Fatal(u)
	}
}
