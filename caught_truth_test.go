package main

import "testing"

func TestCaughtAssertionTruth(t *testing.T) {
	for _, tc := range []struct {
		expr           string
		always, caught bool
	}{
		{"True", true, false},
		{"1 == 1", true, false}, {"1 == 2", false, true},
		{"'a' == 'a'", true, false}, {"'a' == 'b'", false, true},
		{"True == True", true, false}, {"True == False", false, true},
		{"'x'.startswith('')", true, false}, {"'x'.startswith('y')", false, true},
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

func TestCaughtProductionResult(t *testing.T) {
	for _, expr := range []string{"obj.amount(items)==3", "obj.quote(items)['ready']==3", "ordinary()==3"} {
		t.Run(expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"price.py":      priceReader,
				"test_price.py": readPrice + "    try:\n        assert " + expr + "\n    except AssertionError:\n        pass\n",
			})
			if !hasRule(r, "T624") || hasRule(r, "T405") {
				t.Fatal("failure of the production check is swallowed")
			}
		})
	}
}
