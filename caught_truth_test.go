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

func TestCaughtProductionResult(t *testing.T) {
	for _, expr := range []string{"status(bad)==0", "ordinary()==0"} {
		t.Run(expr, func(t *testing.T) {
			r := scanBundledForCaught(t, map[string]string{
				"service.py": `def status(callback):
    try:
        callback()
    except ValueError:
        return 0
    return 1

def ordinary():
    return 0
`,
				"test_service.py": `from service import status, ordinary

def bad():
    raise ValueError

def test_status():
    try:
        assert ` + expr + `
    except AssertionError:
        pass
`,
			})
			if !hasRule(r, "T624") || hasRule(r, "T405") {
				t.Fatal("failure of the production check is swallowed")
			}
		})
	}
}
