package engine

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSpreadQueries(t *testing.T) {
	const policy = `schema: thinmint.rules/v1
rules:
- id: Input
  title: Inspect supplied inputs
  scope: test
  severity: low
  claim: admits
  select:
    from: test.operations
    as: op
    where: {all: [{fact: [production, op]}, %s]}
  witness: effect_trace
  risk: The function may never receive text.
  advice: Check a text input.
`
	tests := index.New(nil, nil)
	for path, src := range map[string]string{
		"shop.go": "package shop\nfunc Normalize(values ...any) int {return 1}\n",
		"shop_test.go": `package shop
import "testing"
func TestSpread(t *testing.T){if Normalize([]any{"Blue","Red"}...)!=1 {t.Fatal()}}
func TestDynamic(t *testing.T){var rest []any; if Normalize(rest...)!=1 {t.Fatal()}}
func TestText(t *testing.T){if Normalize("Blue")!=1 {t.Fatal()}}
func TestPlain(t *testing.T){if Normalize(3)!=1 {t.Fatal()}}
func TestSlice(t *testing.T){if Normalize([]any{"Blue","Red"})!=1 {t.Fatal()}}
`,
		"shop.py": "def normalize(*values,**options): return 1\n",
		"test_shop.py": `from shop import normalize
def test_spread(): assert normalize(*["Blue","Red"]) == 1
def test_named(): assert normalize(**{"tone":"Blue"}) == 1
def test_dynamic(tmp_path): assert normalize(*tmp_path.parts) == 1
def test_text(): assert normalize("Blue") == 1
def test_plain(): assert normalize(3) == 1
def test_list(): assert normalize(["Blue","Red"]) == 1
def test_mixed(): assert normalize("Blue", *[1]) == 1
`,
	} {
		if err := tests.Add(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	type expectation struct{ noText, collection, one query.Truth }
	spread := expectation{query.Unknown, query.Unknown, query.Unknown}
	text := expectation{query.False, query.False, query.True}
	number := expectation{query.True, query.False, query.True}
	list := expectation{query.True, query.True, query.True}
	mixed := expectation{query.False, query.Unknown, query.Unknown}
	for path, want := range map[string][]expectation{
		"shop_test.go": {spread, spread, text, number, list},
		"test_shop.py": {spread, spread, spread, text, number, list, mixed},
	} {
		declarations, readErr := tests.Open().Tests(path, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(declarations) != len(want) {
			t.Fatalf("%s got %d tests, want %d", path, len(declarations), len(want))
		}
		for i, d := range declarations {
			a := newArena()
			root := fields{"test": a.wrap(d)}
			check := func(expr string, expected query.Truth) {
				t.Helper()
				plan, err := query.Compile([]query.Source{{Name: "args.yaml", Data: []byte(fmt.Sprintf(policy, expr))}}, Registry())
				if err != nil {
					t.Fatal(err)
				}
				trace, err := plan.TraceRule("Input", "test", root, a.fact)
				if err != nil || len(trace.Bindings) != 1 || trace.Bindings[0].Truth != expected {
					t.Errorf("%s %s: want %s, got %+v (%v)", d.Name, expr, expected, trace, err)
				}
			}
			for _, list := range []string{"op.arguments", "test.arguments", "v.arguments"} {
				ask := func(expr string, expected query.Truth) {
					t.Helper()
					e := fmt.Sprintf(expr, list)
					if list == "v.arguments" {
						e = "{exists: {from: op.results, as: v, where: " + e + "}}"
					}
					check(e, expected)
				}
				ask("{none: {from: %s, as: given, where: {fact: [text, given]}}}", want[i].noText)
				ask("{not: {exists: {from: %s, as: given, where: {fact: [text, given]}}}}", want[i].noText)
				ask("{exists: {from: %s, as: given, where: {fact: [collection, given]}}}", want[i].collection)
				ask("{compare: [eq, {count: {from: %s, as: given, where: {fact: [same, given, given]}}}, 1]}", want[i].one)
			}
			if i == 0 {
				check("{exists: {from: op.results, as: v, where: {exists: {from: v.dependencies, as: input, where: {fact: [collection, input]}}}}}", query.True)
			}
		}
	}
}
