package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestFM03FallibilityAndBoundRoleControls(t *testing.T) {
	t.Run("expected_failure fallibility: pure-but-partial vs known-total vs unresolved", func(t *testing.T) {
		const helpers = `
def add_one(x):
    return x + 1

def div_one(x):
    return 1 / x
`
		cases := []struct {
			name     string
			body     string
			wantT627 bool
			wantT626 bool
		}{
			{
				name: "pure-but-partial helper plus subject is fallible and fires T626/T627",
				body: `import pytest
from helpers import div_one

def test_case():
    with pytest.raises(Exception):
        y = div_one(0)
        work(y)
`,
				wantT627: true,
				wantT626: true,
			},
			{
				name: "known-total helper plus single opaque subject clears T626/T627",
				body: `import pytest
from helpers import add_one

def test_case():
    with pytest.raises(Exception):
        y = add_one(1)
        work(y)
`,
				wantT627: false,
				wantT626: false,
			},
			{
				name: "unresolved call plus subject is fallible and fires T626/T627",
				body: `import pytest

def test_case():
    with pytest.raises(Exception):
        y = unknown_setup()
        work(y)
`,
				wantT627: true,
				wantT626: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{
					"helpers.py":   helpers,
					"test_case.py": tc.body,
				})
				got627 := hasRule(rep, "T627")
				got626 := hasRule(rep, "T626")
				if got627 != tc.wantT627 {
					t.Errorf("T627 = %v, want %v", got627, tc.wantT627)
				}
				if got626 != tc.wantT626 {
					t.Errorf("T626 = %v, want %v", got626, tc.wantT626)
				}
				// Verify predicate, witness, and competing-site evidence agree when T626 fires.
				if tc.wantT626 {
					var found *engine.Finding
					for _, g := range rep.Groups {
						for i := range g.Findings {
							if g.Findings[i].Rule.ID == "T626" {
								found = &g.Findings[i]
								break
							}
						}
					}
					if found == nil || found.Witness == nil || found.Witness.Type != "source_span" || found.Witness.Value == "" {
						t.Fatalf("expected T626 competing-site source_span witness, got %+v", found)
					}
				}
			})
		}
	})

	t.Run("bound framework role vs no-binding control", func(t *testing.T) {
		bound := lossScan(t, nil, map[string]string{
			"test_bound.py": `import pytest

def test_bound():
    with pytest.raises(Exception):
        prep()
        work(-1)
`,
		})
		if !hasRule(bound, "T626") || !hasRule(bound, "T627") {
			t.Fatalf("expected bound pytest.raises(Exception) to fire T626 and T627, got groups=%d", len(bound.Groups))
		}

		unbound := lossScan(t, nil, map[string]string{
			"test_unbound.py": `def raises(exc):
    return exc

def test_unbound():
    with raises(Exception):
        prep()
        work(-1)
`,
		})
		if hasRule(unbound, "T626") || hasRule(unbound, "T627") {
			t.Fatalf("unbound local raises(Exception) without framework import must not bind expected_failure role; got groups=%+v", unbound.Groups)
		}
	})
}
