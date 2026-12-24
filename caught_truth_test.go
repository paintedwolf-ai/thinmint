package main

import "testing"

func TestCaughtAssertionTruth(t *testing.T) {
	for _, tc := range []struct {
		expr           string
		always, caught bool
	}{
		{"True", true, false},
		{"0.5", true, false}, {"+0.5", true, false}, {"-0.5", true, false},
		{"-0.0", false, true}, {"+0", false, true}, {"0", false, true},
		{"-Price()", false, true},
		{"tmp_path.name", false, true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"test_price.py": "class Price:\n    def __neg__(self): return 0\n\ndef test_price(tmp_path):\n    try:\n        assert " + tc.expr + "\n    except AssertionError:\n        pass\n",
			})
			if always, caught := hasRule(r, "T405"), hasRule(r, "T624"); always != tc.always || caught != tc.caught {
				t.Errorf("always passes = %v, caught failure = %v, want %v and %v", always, caught, tc.always, tc.caught)
			}
		})
	}
}

func TestCaughtFailureOnlyOnUndecidedArm(t *testing.T) {
	test := lowerSingleTest(t, "test_account.py", `def test_account(tmp_path, request):
    if tmp_path.name:
        assert tmp_path.parent
        valid = -0.5
    else:
        valid = request.node
    try:
        assert valid
    except AssertionError:
        pass
`)
	var success, possible, caught bool
	for _, p := range test.Paths {
		if len(p.Checks) == 0 {
			continue
		}
		if p.Checks[0].Line == 3 {
			if p.HasCaughtFailure() {
				t.Fatal("a known true assertion reached its handler")
			}
			success = true
		} else if p.HasCaughtFailure() {
			caught = true
		} else {
			possible = true
		}
	}
	if !success || !possible || !caught {
		t.Fatalf("known pass=%v, undecided pass=%v, caught failure=%v", success, possible, caught)
	}
}
