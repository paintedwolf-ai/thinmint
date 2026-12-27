package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func indexWithChecks(t *testing.T, table string) *index.Index {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checks_external.yaml")
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	return index.New(nil, rows)
}

func TestCheckedVariant(t *testing.T) {
	idx := indexWithChecks(t, `framework: outcomes
surfaces: [rs]
bind: [{import: outcomes, space: macro}]
failure: throw
throws: std::any::Any
names:
  assert_ok: {effect: check, kind: variant, subject: {argument: 0}}
`)
	const file = "tests/check.rs"
	if err := idx.Add(file, []byte(`
#[test]
fn bound() { outcomes::assert_ok!(Ok::<u8, ()>(1)); }

#[test]
fn unrelated() { other::assert_ok!(Ok::<u8, ()>(1)); }
`)); err != nil {
		t.Fatal(err)
	}
	tests, readErr := idx.Open().Tests(file, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 2 {
		t.Fatalf("discovered %d tests", len(tests))
	}
	for _, test := range tests {
		if test.Name == "unrelated" {
			if len(test.Checks) != 0 || len(test.Unknowns) == 0 {
				t.Error("unbound macro must stay unresolved")
			}
			continue
		}
		if test.Name != "bound" || len(test.Checks) != 1 {
			t.Fatalf("%s: %d checks", test.Name, len(test.Checks))
		}
		a := newArena()
		n := a.wrap(test.Checks[0])
		if a.fact("check_operator", []any{n, "variant"}) != query.True || a.fact("check_operator", []any{n, "equal"}) != query.False {
			t.Error("expected an explicit variant check distinct from equality")
		}
	}
}
