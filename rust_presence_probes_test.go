package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRustPresenceUncertaintyAndControls(t *testing.T) {
	t.Run("T103 ExplainRule proves Unknown on Option is_some and expect wrappers", func(t *testing.T) {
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
		if err := os.WriteFile(filepath.Join(dir, "pres.rs"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "init", "-q")
		runGit(t, dir, "add", "pres.rs")

		// Verify test discovery and exact lowered check kinds/variants.
		idx := &graph.Index{Frameworks: frameworks.Builtin()}
		if err := idx.Add("pres.rs", []byte(src)); err != nil {
			t.Fatalf("idx.Add: %v", err)
		}
		tests := idx.Lowerer(map[string]bool{"pres.rs": true})("pres.rs")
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

		// Verify T103 evaluates to Unknown (abstains rather than emitting a bare-scalar witness).
		plan, err := compile("", false)
		if err != nil {
			t.Fatalf("compile: %v", err)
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
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T103", "pres.rs::"+name)
			if err != nil {
				t.Fatalf("ExplainRule(T103, %s): %v", name, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown {
				t.Fatalf("ExplainRule(T103, %s): want 1 Unknown binding, got %+v", name, why.Bindings)
			}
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
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let _ = parse(\"a\").unwrap_or_else(|_| \"panic!\"); }\n",
				wantPresent: false,
			},
			{
				name:        "conditional rooted panic closure with fallback",
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let cond = false; let _ = parse(\"a\").unwrap_or_else(|_| if cond { ::std::panic!() } else { \"fallback\" }); }\n",
				wantPresent: false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				idx := &graph.Index{Frameworks: frameworks.Builtin()}
				if err := idx.Add("lib.rs", []byte(tc.src)); err != nil {
					t.Fatalf("idx.Add: %v", err)
				}
				tests := idx.Lowerer(map[string]bool{"lib.rs": true})("lib.rs")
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
