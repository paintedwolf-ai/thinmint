package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRustPresenceUncertaintyAndControls(t *testing.T) {
	t.Run("Rust variant and Python scalar presence", func(t *testing.T) {
		dir := t.TempDir()
		src := `fn tag(x: &str) -> Option<&str> { Some(x) }
#[test]
fn some_variant() {
    assert!(tag("a").is_some());
}
`
		pyProd := "def tag(text):\n    return str(text + \"!\")\n"
		pyTest := "from prod import tag\ndef test_presence():\n    assert tag(\"a\")\ndef test_exact_equality():\n    assert tag(\"a\") == \"a!\"\n"
		if err := os.WriteFile(filepath.Join(dir, "pres.rs"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "prod.py"), []byte(pyProd), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test_pres.py"), []byte(pyTest), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "init", "-q")
		runGit(t, dir, "add", "pres.rs", "prod.py", "test_pres.py")

		const probeYAML = `schema: thinmint.rules/v1
rules:
- id: P_PRESENCE
  title: Presence probe
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - any:
        - fact: [check_operator, item, present]
        - fact: [check_operator, item, truthy]
        - fact: [check_operator, item, variant]
      - fact: [accepts, test, item.subject, argument]
  witness: typed_value
  risk: Probe only.
  advice: Probe only.
`
		plan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(probeYAML)}}, engine.Registry())
		if err != nil {
			t.Fatalf("compile probe: %v", err)
		}
		orig, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })

		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}
		if rep.Run.Tests != 3 || rep.Run.Languages["rs"] != 1 || rep.Run.Languages["py"] != 2 {
			t.Fatalf("expected two Python tests and one Rust test, got %d", rep.Run.Tests)
		}

		if why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "P_PRESENCE", "test_pres.py::test_presence"); err != nil {
			t.Fatalf("ExplainRule(test_presence): %v", err)
		} else if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.True {
			t.Fatalf("ExplainRule(test_presence): want 1 True binding, got %+v", why.Bindings)
		}
		if why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "P_PRESENCE", "test_pres.py::test_exact_equality"); err != nil {
			t.Fatalf("ExplainRule(test_exact_equality): %v", err)
		} else if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.False {
			t.Fatalf("ExplainRule(test_exact_equality): want 1 False binding, got %+v", why.Bindings)
		}
	})
}
