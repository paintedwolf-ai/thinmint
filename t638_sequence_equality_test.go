package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestT638OutsideLoopSequenceEqualityConstraint(t *testing.T) {
	src := `from prod import build, build_other

def test_same_binding_eq_clears():
    items = build()
    for got, want in zip(items, [1, 2]):
        assert got == want
    assert items == [1, 2]

def test_reversed_operand_eq_clears():
    items = build()
    for got, want in zip(items, [1, 2]):
        assert got == want
    assert [1, 2] == items

def test_unrelated_binding_eq_still_fires():
    items = build()
    other = build_other()
    for got, want in zip(items, [1, 2]):
        assert got == want
    assert other == [1, 2]

def test_reflexive_eq_still_fires():
    items = build()
    for got, want in zip(items, [1, 2]):
        assert got == want
    assert items == items

def test_inequality_still_fires():
    items = build()
    for got, want in zip(items, [1, 2]):
        assert got == want
    assert items != [1, 2]

def test_in_loop_eq_still_fires():
    items = build()
    for got, want in zip(items, [1, 2]):
        assert got == want
        assert items == [1, 2]
`
	prod := "def build():\n    return [1, 2]\n\ndef build_other():\n    return [1, 2]\n"
	scanRevisions(t, map[string]string{"README": "fixture\n"}, map[string]string{"prod.py": prod, "test_zip_eq.py": src})
	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatalf("engine.Scan failed: %v", err)
	}

	findT638 := func(testName string) (*engine.Finding, bool) {
		for _, g := range rep.Groups {
			if g.Test != testName {
				continue
			}
			for i := range g.Findings {
				if g.Findings[i].Rule.ID == "T638" {
					return &g.Findings[i], true
				}
			}
		}
		return nil, false
	}

	for _, clearCase := range []string{"test_same_binding_eq_clears", "test_reversed_operand_eq_clears"} {
		if f, ok := findT638(clearCase); ok {
			t.Errorf("%s must clear T638 when outside-loop equality constrains the zipped binding, got %+v", clearCase, f)
		}
	}
	for _, fireCase := range []string{
		"test_unrelated_binding_eq_still_fires",
		"test_reflexive_eq_still_fires",
		"test_inequality_still_fires",
		"test_in_loop_eq_still_fires",
	} {
		f, ok := findT638(fireCase)
		if !ok {
			t.Errorf("%s must still fire T638", fireCase)
			continue
		}
		if !strings.Contains(f.Evidence, "got == want") {
			t.Errorf("%s expected got == want evidence, got %q", fireCase, f.Evidence)
		}
	}
}
