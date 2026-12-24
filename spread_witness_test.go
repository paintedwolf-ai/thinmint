package main

import "testing"

func TestSpreadArgumentWitness(t *testing.T) {
	for _, tc := range []struct {
		args      string
		unchanged bool
	}{
		{"word", true},
		{"*word", false}, // Neither character could pass the substring check.
		{"word, *suffix", true},
	} {
		t.Run(tc.args, func(t *testing.T) {
			report := lossScan(t, nil, map[string]string{
				"shop.py":      "def tag(*parts): return ''.join(parts) + '!'\n",
				"test_shop.py": "from shop import tag\ndef test_tag():\n    word = 'ab'\n    suffix = ['c']\n    assert 'ab' in tag(" + tc.args + ")\n",
			})
			if report.Run.Tests != 1 || hasRule(report, "T307") != tc.unchanged {
				t.Fatalf("expected unchanged argument claim = %t for one test, got %d tests and %+v", tc.unchanged, report.Run.Tests, report.Groups)
			}
			for _, g := range report.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T307" && (f.Witness == nil || f.Witness.Value != "ab" || !f.Witness.Validated) {
						t.Fatalf("expected validated input ab, got %+v", f.Witness)
					}
				}
			}
		})
	}
}
