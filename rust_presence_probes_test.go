package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestRustPresenceProbes(t *testing.T) {
	t.Run("T103 abstains on Rust Option Some, exact Some control, and expect wrappers", func(t *testing.T) {
		cases := []struct {
			name string
			src  string
		}{
			{
				name: "Some(x) with is_some",
				src:  "fn tag(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn presence_only() {\n    assert!(tag(\"a\").is_some());\n}\n",
			},
			{
				name: "Some(x) with exact Some control",
				src:  "fn tag(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn content_checked() {\n    assert_eq!(tag(\"a\"), Some(\"a\"));\n}\n",
			},
			{
				name: "Some(x) with expect wrapper",
				src:  "fn tag(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn presence_expect() {\n    tag(\"a\").expect(\"present\");\n}\n",
			},
			{
				name: "None producer with expect wrapper",
				src:  "fn tag(_x: &str) -> Option<&str> { None }\n#[test]\nfn presence_expect_none() {\n    tag(\"a\").expect(\"present\");\n}\n",
			},
			{
				name: "unwrap_or_else unconditional panic wrapper",
				src:  "fn tag(_x: &str) -> Option<&str> { None }\n#[test]\nfn presence_unwrap_panic() {\n    tag(\"a\").unwrap_or_else(|| panic!(\"missing\"));\n}\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := lossScan(t, nil, map[string]string{"pres.rs": tc.src})
				if hasRule(r, "T103") {
					t.Fatalf("T103 must abstain rather than emit a bare-scalar witness for %s (groups=%+v)", tc.name, r.Groups)
				}
			})
		}
	})

	t.Run("T700 supports Rust type route and preserves Some variant observation as unknown", func(t *testing.T) {
		typeMatch := "fn parse(x: i32) -> i32 { x }\n#[test]\nfn distinct_type() {\n    let a = parse(1);\n    let b = parse(2);\n    assert!(<dyn std::any::Any>::is::<i32>(&a));\n    assert!(<dyn std::any::Any>::is::<i32>(&b));\n}\n"
		if r := lossScan(t, nil, map[string]string{"parse.rs": typeMatch}); !hasRule(r, "T700") {
			t.Fatalf("expected T700 match on Rust type route, got groups=%d warnings=%v", len(r.Groups), r.Run.Warnings)
		}

		typeControl := "fn parse(x: i32) -> i32 { x }\n#[test]\nfn distinct_content() {\n    let a = parse(1);\n    let b = parse(2);\n    assert!(<dyn std::any::Any>::is::<i32>(&a));\n    assert_eq!(a, 1);\n    assert!(<dyn std::any::Any>::is::<i32>(&b));\n}\n"
		if r := lossScan(t, nil, map[string]string{"parse.rs": typeControl}); hasRule(r, "T700") {
			t.Fatalf("expected T700 to clear when content is checked on Rust type route, got groups=%+v", r.Groups)
		}

		// Presence route with Some(x): retains variant: "Some" observation, abstains cleanly on T700.
		presenceProbe := "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn distinct_presence() {\n    assert!(parse(\"a\").is_some());\n    assert!(parse(\"b\").is_some());\n}\n"
		if r := lossScan(t, nil, map[string]string{"parse.rs": presenceProbe}); hasRule(r, "T700") {
			t.Fatalf("expected T700 to abstain on unresolved Some(x) presence probe, got groups=%+v", r.Groups)
		}
		idx := &graph.Index{Frameworks: frameworks.Builtin()}
		if err := idx.Add("parse.rs", []byte(presenceProbe)); err != nil {
			t.Fatalf("idx.Add: %v", err)
		}
		tests := idx.Lowerer(map[string]bool{"parse.rs": true})("parse.rs")
		if len(tests) != 1 {
			t.Fatalf("expected 1 Rust test, got %d", len(tests))
		}
		var sawSomeVariant bool
		for _, c := range tests[0].Checks {
			if c.Kind == "variant" && c.Variant == "Some" {
				sawSomeVariant = true
			}
		}
		if !sawSomeVariant {
			t.Fatalf("expected is_some() to retain variant=Some check, got checks=%+v", tests[0].Checks)
		}

		presenceControl := "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn distinct_content() {\n    assert_eq!(parse(\"a\"), Some(\"a\"));\n    assert_eq!(parse(\"b\"), Some(\"b\"));\n}\n"
		if r := lossScan(t, nil, map[string]string{"parse.rs": presenceControl}); hasRule(r, "T700") {
			t.Fatalf("expected T700 not to fire on exact Some control, got groups=%+v", r.Groups)
		}
	})

	t.Run("unwrap_or_else requires parsed unconditional panic closure", func(t *testing.T) {
		cases := []struct {
			name        string
			src         string
			wantPresent bool
		}{
			{
				name:        "unconditional panic expression closure",
				src:         "fn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn t() { parse(1).unwrap_or_else(|| panic!(\"bad\")); }\n",
				wantPresent: true,
			},
			{
				name:        "unconditional panic block closure",
				src:         "fn parse(x: i32) -> Option<i32> { Some(x) }\n#[test]\nfn t() { parse(1).unwrap_or_else(|| { panic!(\"bad\"); }); }\n",
				wantPresent: true,
			},
			{
				name:        "harmless string literal containing panic!",
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let _ = parse(\"a\").unwrap_or_else(|_| \"panic!\"); }\n",
				wantPresent: false,
			},
			{
				name:        "conditional panic closure with fallback",
				src:         "fn parse(x: &str) -> Option<&str> { Some(x) }\n#[test]\nfn t() { let cond = false; let _ = parse(\"a\").unwrap_or_else(|_| if cond { panic!() } else { \"fallback\" }); }\n",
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
				if len(tests) != 1 {
					t.Fatalf("expected 1 test, got %d", len(tests))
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

	t.Run("T700 satisfies RequireSurfaces and T103 inline examples pass with present_checks conformance", func(t *testing.T) {
		plan, err := compile("", false)
		if err != nil {
			t.Fatalf("compile: %v", err)
		}
		rep700, err := engine.TestRuleExamples(plan, engine.Options{
			Frameworks:      frameworks.Builtin(),
			Rules:           []string{"T700"},
			RequireExamples: true,
			RequireSurfaces: true,
		})
		if err != nil {
			t.Fatalf("TestRuleExamples T700: %v", err)
		}
		if len(rep700.Failures) > 0 {
			t.Fatalf("unexpected T700 example failures: %+v", rep700.Failures)
		}
		rep103, err := engine.TestRuleExamples(plan, engine.Options{
			Frameworks:      frameworks.Builtin(),
			Rules:           []string{"T103"},
			RequireExamples: true,
		})
		if err != nil {
			t.Fatalf("TestRuleExamples T103: %v", err)
		}
		if len(rep103.Failures) > 0 {
			t.Fatalf("unexpected T103 example failures: %+v", rep103.Failures)
		}
		stBySurf, err := graph.EvaluateConstructConformance("present_checks", frameworks.Builtin())
		if err != nil {
			t.Fatalf("EvaluateConstructConformance(present_checks): %v", err)
		}
		if stBySurf["rs"].Supported || stBySurf["rs"].Reason == "" {
			t.Fatalf("expected present_checks unsupported on rs with non-empty reason, got %+v", stBySurf["rs"])
		}
	})
}
