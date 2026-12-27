package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestObservedWriteQueries(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
- id: LocalWrite
  title: Local state change
  scope: test
  severity: low
  claim: admits
  select:
    from: test.operations
    as: op
    where:
      all:
      - fact: [production, op]
      - exists:
          from: op.effects
          as: e
          where:
            fact: [has_subject, e]
  witness: effect_trace
  risk: The operation changes local state.
  advice: Inspect the effect.
  examples:
  - name: go_local_helper
    surface: go
    expect: clear
    files:
      save_test.go: |
        package save
        import "testing"
        type Box struct{ n int }
        func enable(obj *Box) bool { obj.n = 1; return true }
        func TestSave(t *testing.T) {
            obj := &Box{}
            if enable(obj) != true { t.Fatal() }
        }
  - name: py_local_helper
    surface: py
    expect: clear
    files:
      test_save.py: |
        def enable(obj):
            obj['n'] = 1
            return True
        def test_save():
            obj = {'n': 0}
            assert enable(obj) == True
- id: Observed
  title: Observed state change
  scope: test
  severity: low
  claim: admits
  select:
    from: test.operations
    as: op
    where:
      exists:
        from: test.checks
        as: c
        where:
          fact: [observes_effect, c, op]
  witness: effect_trace
  risk: An assertion depends on mutable state.
  advice: Confirm the expected value.
`
	plan, err := query.Compile([]query.Source{{Name: "effects.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	helpers, err := TestRuleExamples(plan, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if helpers.Passed != 2 || len(helpers.Failures) > 0 {
		t.Fatalf("local helper controls: %+v", helpers)
	}
	for _, lang := range []struct {
		prod, body, path, setup, read, other, divide, end string
	}{
		{"prod.go", "package save\ntype Box struct{ n int }\nfunc enable(obj *Box) bool { obj.n=1; return true }", "save_test.go",
			`package save
import "testing"
func TestSave(t *testing.T) {
	obj := &Box{}
	ok := enable(obj)
	if ok != true { t.Fatal() }
`, "if obj.n != 1 { t.Fatal() }", "other := &Box{}; if other.n != 0 { t.Fatal() }", "_ = 1 / obj.n", "\n}"},
		{"prod.py", "def enable(obj):\n    obj['n'] = 1\n    return True\n", "test_save.py",
			`from prod import enable
def test_save():
    obj = {'n': 0}
    ok = enable(obj)
    assert ok == True
    `, "assert obj['n'] == 1", "other = {'n': 0}\n    assert other['n'] == 0", "_ = 1 / obj['n']", "\n"},
	} {
		for _, use := range []string{"", lang.read, lang.other, lang.divide} {
			idx := index.New(nil, nil)
			if err := idx.Add(lang.prod, []byte(lang.body)); err != nil {
				t.Fatal(err)
			}
			if err := idx.Add(lang.path, []byte(lang.setup+use+lang.end)); err != nil {
				t.Fatal(err)
			}
			tests, readErr := idx.Open().Tests(lang.path, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 {
				t.Fatalf("%s: got %d tests", lang.path, len(tests))
			}
			a := newArena()
			for rule, want := range map[string]query.Truth{"LocalWrite": query.True, "Observed": truth(use == lang.read)} {
				tr, err := plan.TraceRule(rule, "test", fields{"test": a.wrap(tests[0])}, a.fact)
				if err != nil {
					t.Fatal(err)
				}
				if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != want {
					t.Errorf("%s %q %s: want %v, got %+v", lang.path, use, rule, want, tr.Bindings)
				}
			}
		}
	}
}
