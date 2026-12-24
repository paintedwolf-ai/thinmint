package lower_test

import "testing"

func TestSignedNumberBranches(t *testing.T) {
	for _, tc := range []struct {
		expr             string
		thenArm, elseArm bool
	}{
		{"0.5", true, false}, {"-0.5", true, false}, {"+3", true, false},
		{"-0.0", false, true}, {"+0", false, true},
		{"-Price()", true, true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			source := "class Price:\n    def __neg__(self): return 0\n\ndef test_price(tmp_path):\n    if " + tc.expr + ":\n        assert tmp_path.name\n    else:\n        assert tmp_path.parent\n"
			tests := lowerSource(t, map[string]string{"test_price.py": source})
			var yes, no bool
			for _, test := range tests {
				for _, path := range test.Paths {
					for _, check := range path.Checks {
						yes = yes || check.Line == 6
						no = no || check.Line == 8
					}
				}
			}
			if yes != tc.thenArm || no != tc.elseArm {
				t.Errorf("reached branches = %v, %v; want %v, %v", yes, no, tc.thenArm, tc.elseArm)
			}
		})
	}
}
