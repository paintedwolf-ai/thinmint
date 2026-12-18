package graph

import "testing"

func TestDeclaredOutcomePositions(t *testing.T) {
	src := `package demo
func outputs() (first,second *Record,list []int,problem error) {return nil,nil,nil,nil}
func TestKinds(t *testing.T){
 a,b,c,d:=outputs()
 if a==nil{t.Fatal()}
 if b==nil{t.Fatal()}
 if c==nil{t.Fatal()}
 if d==nil{t.Fatal()}
}`
	x := one(t, "kind_test.go", src)
	want := []string{"pointer", "pointer", "slice", "error"}
	if len(x.Checks) != len(want) {
		t.Fatalf("missing observed results %+v", x)
	}
	for i, c := range x.Checks {
		if got := GoResult(c.Operands[0]); got != want[i] {
			t.Errorf("output %d got %q", i, got)
		}
	}
}

func TestExceptionMatcherConstraints(t *testing.T) {
	for _, tt := range []struct {
		src    string
		accept bool
	}{
		{"with pytest.raises(Exception):\n        run()", true},
		{"with pytest.raises(ValueError):\n        run()", false},
		{"with pytest.raises(Exception) as saved:\n        run()", false},
		{"with pytest.raises(Exception,match='x'):\n        run()", false},
		{"with pytest.raises(Exception):\n        run()\n        other()", false},
		{"with self.assertRaises(Exception):\n        run()", true},
	} {
		x := one(t, "test_exc.py", "import pytest\ndef test_check():\n    "+tt.src+"\n")
		found := false
		for _, check := range x.Checks {
			if check.Kind == "throws" && check.Variant == "any" {
				found = true
			}
		}
		if found != tt.accept {
			t.Errorf("%s observed unrestricted throw=%v", tt.src, found)
		}
	}
}
