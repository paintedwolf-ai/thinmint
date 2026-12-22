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

func TestMatchExpectedFailureContract(t *testing.T) {
	for _, tt := range []struct {
		name     string
		variant  string
		expected []string
		thrown   string
		kind     throwKind
		want     clauseMatchKind
	}{
		{"root catches Exception subclass", "root_failure", nil, "ValueError", throwException, clauseDefinite},
		{"root catches AssertionError", "root_failure", nil, "AssertionError", throwAssertion, clauseDefinite},
		{"root preserves uncertainty for SystemExit", "root_failure", nil, "SystemExit", throwUnknown, clauseUncertain},
		{"root preserves uncertainty for KeyboardInterrupt", "root_failure", nil, "KeyboardInterrupt", throwUnknown, clauseUncertain},
		{"root preserves uncertainty for GeneratorExit", "root_failure", nil, "GeneratorExit", throwUnknown, clauseUncertain},
		{"warning never catches exception", "warning", nil, "ValueError", throwException, clauseNo},
		{"unknown contract stays uncertain", "unknown_failure", nil, "ValueError", throwException, clauseUncertain},
		{"empty contract (e.g. match=) stays uncertain", "", nil, "ValueError", throwException, clauseUncertain},
		{"tuple definite match", "", []string{"py:builtin:ValueError", "py:builtin:TypeError"}, "ValueError", throwException, clauseDefinite},
		{"tuple definite non-match", "", []string{"py:builtin:ValueError", "py:builtin:TypeError"}, "KeyError", throwException, clauseNo},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchExpectedFailure(tt.variant, tt.expected, tt.thrown, tt.kind); got != tt.want {
				t.Fatalf("matchExpectedFailure(%q, %v, %q, %v) = %v, want %v", tt.variant, tt.expected, tt.thrown, tt.kind, got, tt.want)
			}
		})
	}

	// End-to-end: SystemExit under Exception or BaseException preserves uncertainty
	// (neither definite catch nor definite escape).
	for _, exc := range []string{"Exception", "BaseException"} {
		for _, raised := range []string{"SystemExit", "KeyboardInterrupt", "GeneratorExit"} {
			src := "import pytest\ndef test_base_exc():\n    with pytest.raises(" + exc + "):\n        raise " + raised + "()\n    assert 1 == 1\n"
			x := one(t, "test_base_exc.py", src)
			if len(x.Paths) == 0 {
				t.Fatalf("%s/%s: expected at least one path", exc, raised)
			}
			for _, p := range x.Paths {
				if !p.Unknown {
					t.Errorf("%s/%s: expected Unknown=true on path, got %+v", exc, raised, p)
				}
			}
		}
	}

	// End-to-end: pytest.warns does not treat a non-throwing body as failed,
	// so continuation past the block still reaches post-block assertions.
	warnSrc := "import pytest\ndef test_warn(x):\n    with pytest.warns(UserWarning):\n        emit(x)\n    assert x == 1\n"
	wx := one(t, "test_warn.py", warnSrc)
	reachedPostCheck := false
	for _, p := range wx.Paths {
		for _, c := range p.Checks {
			if c.Kind == "equal" {
				reachedPostCheck = true
			}
		}
	}
	if !reachedPostCheck {
		t.Errorf("pytest.warns non-throwing body failed to reach post-block assertion; paths=%+v", wx.Paths)
	}
}
