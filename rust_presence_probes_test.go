package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRustPresenceUncertaintyAndControls(t *testing.T) {
	t.Run("ExplainRule proves Unknown on Rust Option is_some and expect wrappers with scalar presence control", func(t *testing.T) {
		dir := t.TempDir()
		src := `fn tag(x: &str) -> Option<&str> { Some(x) }
fn missing(_x: &str) -> Option<&str> { None }
#[test]
fn some_variant() {
    assert!(tag("a").is_some());
}
#[test]
fn expect_some() {
    tag("a").expect("present");
}
#[test]
fn expect_none() {
    missing("a").expect("present");
}
#[test]
fn unwrap_or_else_rooted_panic() {
    missing("a").unwrap_or_else(|| ::std::panic!("missing"));
}
`
		pyProd := "def tag(text):\n    return str(text + \"!\")\n"
		pyTest := "from prod import tag\ndef test_presence_alternatives():\n    assert tag(\"a\")\ndef test_exact_equality():\n    assert tag(\"a\") == \"a!\"\n"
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

		// Verify test discovery and exact lowered check kinds/variants.
		idx := index.New(map[string]bool{"pres.rs": true}, frameworks.Builtin())
		if err := idx.Add("pres.rs", []byte(src)); err != nil {
			t.Fatalf("idx.Add: %v", err)
		}
		tests := idx.Open().Tests("pres.rs")
		if len(tests) != 4 {
			t.Fatalf("expected 4 Rust tests, got %d", len(tests))
		}
		wantCheck := map[string][2]string{
			"some_variant":                {"variant", "Some"},
			"expect_some":                 {"present", "unwrap"},
			"expect_none":                 {"present", "unwrap"},
			"unwrap_or_else_rooted_panic": {"present", "unwrap"},
		}
		for _, test := range tests {
			want, ok := wantCheck[test.Name]
			if !ok {
				continue
			}
			var found bool
			for _, c := range test.Checks {
				if c.Kind == want[0] && c.Variant == want[1] {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s: expected check %s/%s, got %+v", test.Name, want[0], want[1], test.Checks)
			}
		}

		// Compile a minimal test-only probe over alternatives + presence/variant
		// to verify both Rust abstention (Unknown) and scalar alternatives replay
		// (True on presence-only vs False on exact equality).
		const probeYAML = `schema: thinmint.rules/v1
rules:
- id: P_PRESENCE_ALT
  title: Presence alternatives probe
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
      - fact: [alternatives, test, item.subject]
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
		for _, name := range []string{"some_variant", "expect_some", "expect_none", "unwrap_or_else_rooted_panic"} {
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "P_PRESENCE_ALT", "pres.rs::"+name)
			if err != nil {
				t.Fatalf("ExplainRule(P_PRESENCE_ALT, %s): %v", name, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown {
				t.Fatalf("ExplainRule(P_PRESENCE_ALT, %s): want 1 Unknown binding, got %+v", name, why.Bindings)
			}
		}
		if why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "P_PRESENCE_ALT", "test_pres.py::test_presence_alternatives"); err != nil {
			t.Fatalf("ExplainRule(test_presence_alternatives): %v", err)
		} else if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.True {
			t.Fatalf("ExplainRule(test_presence_alternatives): want 1 True binding, got %+v", why.Bindings)
		}
		if why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "P_PRESENCE_ALT", "test_pres.py::test_exact_equality"); err != nil {
			t.Fatalf("ExplainRule(test_exact_equality): %v", err)
		} else if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.False {
			t.Fatalf("ExplainRule(test_exact_equality): want 1 False binding, got %+v", why.Bindings)
		}
	})

	t.Run("unwrap_or_else requires rooted std/core panic and rejects shadowed, string, or conditional callbacks", func(t *testing.T) {
		cases := []struct {
			name        string
			src         string
			wantPresent bool
		}{
			{
				name:        "rooted std panic expression closure",
				src:         "fn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn t() { parse(1).unwrap_or_else(|| ::std::panic!(\"bad\")); }\n",
				wantPresent: true,
			},
			{
				name:        "rooted core panic block closure",
				src:         "fn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn t() { parse(1).unwrap_or_else(|| { ::core::panic!(\"bad\"); }); }\n",
				wantPresent: true,
			},
			{
				name:        "shadowed local macro_rules panic returning value",
				src:         "macro_rules! panic { ($($t:tt)*) => { 0 }; }\nfn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn t() { let _ = parse(1).unwrap_or_else(|| panic!(\"not a panic\")); }\n",
				wantPresent: false,
			},
			{
				name:        "harmless string literal containing panic!",
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let _ = parse(\"a\").unwrap_or_else(|| \"panic!\"); }\n",
				wantPresent: false,
			},
			{
				name:        "conditional rooted panic closure with fallback",
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let cond = false; let _ = parse(\"a\").unwrap_or_else(|| if cond { ::std::panic!() } else { \"fallback\" }); }\n",
				wantPresent: false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				idx := index.New(map[string]bool{"lib.rs": true}, frameworks.Builtin())
				if err := idx.Add("lib.rs", []byte(tc.src)); err != nil {
					t.Fatalf("idx.Add: %v", err)
				}
				tests := idx.Open().Tests("lib.rs")
				if len(tests) != 1 || tests[0].Name != "t" {
					t.Fatalf("expected 1 discovered test named t, got %+v", tests)
				}
				var gotPresent bool
				for _, c := range tests[0].Checks {
					if c.Kind == "present" && c.Variant == "unwrap" {
						gotPresent = true
					}
				}
				if gotPresent != tc.wantPresent {
					t.Fatalf("present/unwrap check = %v, want %v (checks=%+v)", gotPresent, tc.wantPresent, tests[0].Checks)
				}
			})
		}
	})
}
