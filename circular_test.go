package main

import (
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"testing"
)

// Two registries have identical contents. Only declaration identity, the
// specific lookup argument and the polarity of the other checks matter.
func TestMembershipEvidenceAndIndependentControls(t *testing.T) {
	files := map[string]string{
		"registry.py": `ids = ["x", "y"]
others = ["x", "y"]
def member(key):
    return key in ids
`,
		"test_example.py": `from registry import ids as keys, others, member

def test_own():
    for x in keys:
        assert member(x) is True

def test_other():
    for x in others:
        assert member(x) is True

def test_constant():
    for x in keys:
        assert member("x") is True

def test_independent():
    for x in keys:
        assert member(x) is True
    assert member("z") is False

def test_shadow():
    keys = ["x"]
    for x in keys:
        assert member(x) is True

def test_direct():
    keys = ["x"]
    for x in keys:
        assert x in keys

def test_index():
    keys = ["x"]
    for x in range(len(keys)):
        assert x in keys
`,
	}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low", Workers: 1, Rules: []string{"T660", "T661"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 7 || len(r.Groups) != 2 {
		t.Fatalf("unexpected membership populations: %d, %+v", r.Run.Tests, r.Groups)
	}
	want := map[string]string{"test_own": "T660", "test_direct": "T661"}
	for _, g := range r.Groups {
		if len(g.Findings) != 1 || want[g.Test] != g.Findings[0].Rule.ID {
			t.Fatalf("incorrectly inferred membership: %+v", g)
		}
		delete(want, g.Test)
		if g.Test == "test_own" {
			lines := map[int]bool{}
			for _, s := range g.Findings[0].Related {
				if s.Path == "registry.py" {
					lines[s.Line] = true
				}
			}
			if !lines[1] || !lines[3] || lines[2] {
				t.Fatalf("wrong declaration or lookup: %v", lines)
			}
		}
	}
}
