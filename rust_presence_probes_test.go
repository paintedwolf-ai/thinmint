package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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

func TestRustRootImportEvidence(t *testing.T) {
	dir := t.TempDir()
	equalityGate := strings.Replace(constantGate, "check.positive_constant", "check.equal_constant", 1)
	writeGateFiles(t, dir, map[string]string{"rules.yaml": equalityGate})
	plan, err := compile(filepath.Join(dir, "rules.yaml"), false)
	if err != nil {
		t.Fatal(err)
	}
	const pkg = "[package]\nname='shop'\nversion='0.1.0'\n"
	const inherited = "edition.workspace=true\n[workspace.package]\nedition='2021'\n"
	const glob = "pub use shop_core::*;"
	for name, test := range map[string]string{
		"pretty_assertions": `use pretty_assertions::assert_str_eq;
#[test] fn price(){assert_str_eq!("x","x");}`,
		"tokio": `use tokio::test as tokio_test;
#[tokio_test] async fn price(){assert_eq!(1,1);}`,
	} {
		for _, tc := range []struct {
			label, edition, root string
			finding, assumed     bool
		}{
			{"modern", "edition='2021'", glob, true, false},
			{"function body", inherited, "fn other(){let x=;}", true, false},
			{"external", inherited, glob, true, true},
			{"value space", inherited, glob + " fn " + name + "(){}", true, true},
			{"root item", inherited, "const A:i32=;", false, false},
			{"cycle", inherited, "mod inner{pub use super::*; pub mod " + name + "{}} use self::inner::*;", false, false},
			{"local", inherited, "mod inner{pub mod " + name + "{}} use self::inner::*;", false, false},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				stageFixture(t, nil, map[string]string{"Cargo.toml": pkg + tc.edition + "\n", "src/lib.rs": tc.root + "\nmod money;\n", "src/money.rs": test})
				r := mustScan(t, plan, engine.Options{Workers: 1, Severity: "low"})
				if !tc.finding {
					if len(r.Groups) != 0 {
						t.Fatalf("contested root supplied a finding: %v", r.Groups)
					}
					return
				}
				if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
					t.Fatalf("missing constant check: %+v", r.Groups)
				}
				if (len(r.GateFindings(false)) == 0) != tc.assumed {
					t.Fatalf("unexpected gate with assumptions %v", r.Groups[0].Findings[0].Assumed)
				}
				if tc.assumed {
					a := r.Groups[0].Findings[0].Assumed
					if len(a) != 1 || a[0].Reason == "" || a[0].Name != name || a[0].Span.Path != "src/lib.rs" {
						t.Fatalf("expected an assumption about the root import of %s, got %v", name, a)
					}
				}
			})
		}
	}
}

func TestRustHolderGateEvidence(t *testing.T) {
	dir := t.TempDir()
	equalityGate := strings.Replace(constantGate, "check.positive_constant", "check.equal_constant", 1)
	writeGateFiles(t, dir, map[string]string{"rules.yaml": equalityGate})
	plan, err := compile(filepath.Join(dir, "rules.yaml"), false)
	if err != nil {
		t.Fatal(err)
	}
	type wantHolder struct {
		name string
		text string
	}
	const holderPath = "tests/holder.rs"
	for _, c := range []struct {
		name        string
		src         string
		gates       int
		wantAssumed []wantHolder
		searchFrom  string
	}{
		{
			name: "helper/A",
			src: "struct A { n: i32 }\n" +
				"fn read_n(a: &A) -> i32 { a.n }\n" +
				"static HELD: A = A { n: 1 };\n" +
				"#[test] fn case() { let _n = read_n(&HELD); assert_eq!(1, 1); }\n",
			gates: 1,
		},
		{
			name: "helper/Box<Arc<Box<A>>>",
			src: "use std::sync::{Arc, LazyLock};\n" +
				"struct A { n: i32 }\n" +
				"fn read_n(a: &Box<Arc<Box<A>>>) -> i32 { a.n }\n" +
				"static HELD: LazyLock<Box<Arc<Box<A>>>> = LazyLock::new(|| Box::new(Arc::new(Box::new(A { n: 1 }))));\n" +
				"#[test] fn case() { let _n = read_n(&HELD); assert_eq!(1, 1); }\n",
			gates: 0,
			wantAssumed: []wantHolder{
				{name: "std::boxed::Box", text: "Box<Arc<Box<A>>>"},
				{name: "std::sync::Arc", text: "Arc<Box<A>>"},
				{name: "std::boxed::Box", text: "Box<A>"},
			},
		},
		{
			name: "local/A",
			src: "struct A { n: i32 }\n" +
				"static HELD: A = A { n: 1 };\n" +
				"#[test] fn case() { let a: &A = &HELD; let _n = a.n; assert_eq!(1, 1); }\n",
			gates: 1,
		},
		{
			name: "local/Box<Arc<A>>",
			src: "use std::sync::{Arc, LazyLock};\n" +
				"struct A { n: i32 }\n" +
				"static HELD: LazyLock<Box<Arc<A>>> = LazyLock::new(|| Box::new(Arc::new(A { n: 1 })));\n" +
				"#[test] fn case() { let a: &Box<Arc<A>> = &HELD; let _n = a.n; assert_eq!(1, 1); }\n",
			gates: 0,
			wantAssumed: []wantHolder{
				{name: "std::boxed::Box", text: "Box<Arc<A>>"},
				{name: "std::sync::Arc", text: "Arc<A>"},
			},
			searchFrom: "let a:",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := c.src
			stageFixture(t, nil, map[string]string{
				"Cargo.toml": "[package]\nname='shop'\nversion='0.1.0'\nedition='2021'\n",
				holderPath:   src,
			})
			r := mustScan(t, plan, engine.Options{Workers: 1, Severity: "low"})
			if r.Run.Checks != 1 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || len(r.GateFindings(false)) != c.gates {
				t.Fatalf("expected the constant check and %d blockers, got %+v (%+v)", c.gates, r.Groups, r.Run)
			}
			g := r.Groups[0]
			f := g.Findings[0]
			// Both groups must be complete and otherwise gate-eligible so no
			// unrelated blocker can hide a missing holder assumption.
			if g.Incomplete || g.AmbiguousBase || len(g.Reasons) != 0 {
				t.Fatalf("group must be complete without limitations: incomplete=%v ambiguous=%v reasons=%v",
					g.Incomplete, g.AmbiguousBase, g.Reasons)
			}
			if !f.Rule.Gate || f.Rule.Claim != "cannot_fail" {
				t.Fatalf("finding rule must be gate-eligible cannot_fail: %+v", f.Rule)
			}
			a := f.Assumed
			if len(a) != len(c.wantAssumed) {
				t.Fatalf("assumed count = %d, want %d: %+v", len(a), len(c.wantAssumed), a)
			}
			baseOffset := 0
			if c.searchFrom != "" {
				baseOffset = strings.Index(src, c.searchFrom)
				if baseOffset < 0 {
					t.Fatalf("anchor %q not found in source", c.searchFrom)
				}
			}
			for i, want := range c.wantAssumed {
				rel := strings.Index(src[baseOffset:], want.text)
				if rel < 0 {
					t.Fatalf("layer %d: %q not found in source from %q", i, want.text, c.searchFrom)
				}
				wantStart := baseOffset + rel
				wantEnd := wantStart + len(want.text)
				got := a[i]
				if got.Reason != string(resolve.HolderLacks) || got.Name != want.name ||
					got.Span.Path != holderPath || got.Span.Start != wantStart || got.Span.End != wantEnd {
					t.Errorf("layer %d: got {Reason:%q Name:%q Path:%q Start:%d End:%d}, want {Reason:%q Name:%q Path:%q Start:%d End:%d}",
						i, got.Reason, got.Name, got.Span.Path, got.Span.Start, got.Span.End,
						string(resolve.HolderLacks), want.name, holderPath, wantStart, wantEnd)
				}
				if got.Span.Start >= 0 && got.Span.End <= len(src) && src[got.Span.Start:got.Span.End] != want.text {
					t.Errorf("layer %d: source slice = %q, want %q", i, src[got.Span.Start:got.Span.End], want.text)
				}
			}
		})
	}
}
