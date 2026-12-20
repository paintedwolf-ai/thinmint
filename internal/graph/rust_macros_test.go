package graph

import (
	"slices"
	"testing"
)

func valueByCall(t *testing.T, u *Test, name string) *Value {
	t.Helper()
	for _, op := range u.Operations {
		if op.Name == name && len(op.Results) > 0 {
			return op.Results[0]
		}
	}
	t.Fatalf("no operation named %q in %+v", name, u.Operations)
	return nil
}

func TestRustOutputMacrosLeaveValuesUnreached(t *testing.T) {
	for _, call := range []string{
		`println!("{:?}", got);`,
		`eprintln!("{:?}", got);`,
		`print!("{:?}", got);`,
		`eprint!("{:?}", got);`,
		`dbg!(got);`,
		`std::println!("{:?}", got);`,
	} {
		src := "#[test] fn t() { let got = compute(1); " + call + " assert_eq!(got, 3); }"
		u := one(t, "lib.rs", src)
		got := valueByCall(t, u, "compute")
		if u.Incomplete() || u.Reached(got) || len(u.Checks) != 1 || u.Checks[0].Kind != "equal" {
			t.Fatalf("%s: incomplete=%v reached=%v reasons=%v checks=%v", call, u.Incomplete(), u.Reached(got), u.Reasons, u.Checks)
		}
	}

	// dbg!(expr) in expression position preserves the value identity.
	dbgExpr := one(t, "lib.rs", `#[test] fn t() { let got = dbg!(compute(1)); assert_eq!(got, 3); }`)
	if dbgExpr.Incomplete() || len(dbgExpr.Checks) != 1 || dbgExpr.Checks[0].Operands[0].Name != "compute" {
		t.Fatalf("dbg expr: incomplete=%v checks=%+v", dbgExpr.Incomplete(), dbgExpr.Checks)
	}

	// Control: an unknown macro with expression operands is a call unknown that reaches its operands.
	unk := one(t, "lib.rs", `#[test] fn t() { let got = compute(1); unknown_macro!(got); assert_eq!(got, 3); }`)
	got := valueByCall(t, unk, "compute")
	if unk.Widest() != CallExtent || !unk.Reached(got) || !slices.Contains(unk.Reasons, "macro expansion") {
		t.Fatalf("unknown macro: widest=%v reached=%v reasons=%v", unk.Widest(), unk.Reached(got), unk.Reasons)
	}

	// Control: an unknown macro given only a literal does not reach got.
	lit := one(t, "lib.rs", `#[test] fn t() { let got = compute(1); unknown_macro!("ok"); assert_eq!(got, 3); }`)
	gotLit := valueByCall(t, lit, "compute")
	if lit.Widest() != CallExtent || lit.Reached(gotLit) {
		t.Fatalf("literal macro: widest=%v reached=%v", lit.Widest(), lit.Reached(gotLit))
	}

	// Countercase: a macro with non-expression DSL tokens stays a construct unknown.
	dsl := one(t, "lib.rs", `#[test] fn t() { let got = compute(1); snapshot!(got, @r#"ok"#); }`)
	if dsl.Widest() != ConstructExtent || !slices.Contains(dsl.Reasons, "macro expansion") {
		t.Fatalf("dsl macro: widest=%v reasons=%v", dsl.Widest(), dsl.Reasons)
	}
}

func TestRustFailureMacros(t *testing.T) {
	for _, call := range []string{
		`panic!("boom");`,
		`unreachable!();`,
		`todo!();`,
		`unimplemented!();`,
		`std::panic!("boom");`,
		`core::unreachable!();`,
	} {
		u := one(t, "lib.rs", `#[test] fn t() { `+call+` }`)
		if u.Incomplete() || len(u.Paths) != 1 || u.IsPathSuccessful(u.Paths[0]) {
			t.Fatalf("%s: incomplete=%v paths=%+v", call, u.Incomplete(), u.Paths)
		}
	}
}

func TestRustQualifiedAndImportedAssertMacros(t *testing.T) {
	positives := []struct {
		name, src, kind, variant string
	}{
		{"std assert_eq", `#[test] fn t() { let got = f(1); std::assert_eq!(got, 3); }`, "equal", ""},
		{"core assert_eq", `#[test] fn t() { let got = f(1); core::assert_eq!(got, 3); }`, "equal", ""},
		{"root std assert_ne", `#[test] fn t() { let got = f(1); ::std::assert_ne!(got, 0); }`, "not_equal", ""},
		{"core assert", `#[test] fn t() { let got = f(1); core::assert!(got == 3); }`, "equal", ""},
		{"similar_asserts import", "use similar_asserts::assert_eq;\n#[test] fn t() { let got = f(1); assert_eq!(got, 3); }", "equal", ""},
		{"similar_asserts alias", "use similar_asserts::assert_eq as sim_eq;\n#[test] fn t() { let got = f(1); sim_eq!(got, 3); }", "equal", ""},
		{"similar_asserts glob", "use similar_asserts::*;\n#[test] fn t() { let got = f(1); assert_eq!(got, 3); }", "equal", ""},
		{"similar_asserts mod alias", "use similar_asserts as sa;\n#[test] fn t() { let got = f(1); sa::assert_eq!(got, 3); }", "equal", ""},
		{"similar_asserts qualified", `#[test] fn t() { let got = f(1); similar_asserts::assert_eq!(got, 3); }`, "equal", ""},
		{"pretty_assertions in mod", "mod tests { use pretty_assertions::assert_eq; #[test] fn t() { let got = f(1); assert_eq!(got, 3); } }", "equal", ""},
		{"assert_matches Ok", `#[test] fn t() { let got = f(1); assert_matches!(got, Ok(_)); }`, "variant", "Ok"},
		{"assert_matches Some literal", `use assert_matches::assert_matches; #[test] fn t() { let got = f(1); assert_matches!(got, Some(4)); }`, "variant", "Some"},
		{"assert_matches None", `#[test] fn t() { let got = f(1); assert_matches::assert_matches!(got, None); }`, "variant", "None"},
		{"std assert_matches", `use std::assert_matches::assert_matches; #[test] fn t() { let got = f(1); assert_matches!(got, Err(_)); }`, "variant", "Err"},
	}
	for _, c := range positives {
		u := one(t, "lib.rs", c.src)
		if u.Incomplete() || len(u.Checks) != 1 || u.Checks[0].Kind != c.kind || u.Checks[0].Variant != c.variant {
			t.Fatalf("%s: incomplete=%v reasons=%v checks=%+v", c.name, u.Incomplete(), u.Reasons, u.Checks)
		}
		if u.Checks[0].Operands[0].Name != "f" {
			t.Fatalf("%s: operand0=%+v", c.name, u.Checks[0].Operands[0])
		}
	}

	// Unbound / shadowed look-alikes stay unknown calls reaching their operands.
	unbound := []struct {
		name, src string
	}{
		{"other crate import", "use other_asserts::assert_eq;\n#[test] fn t() { let got = f(1); assert_eq!(got, 3); }"},
		{"other crate qualifier", `#[test] fn t() { let got = f(1); other_asserts::assert_eq!(got, 3); }`},
		{"shadowed qualifier alias", "use other_asserts as similar_asserts;\n#[test] fn t() { let got = f(1); similar_asserts::assert_eq!(got, 3); }"},
		{"local mod shadows crate", "mod similar_asserts {}\n#[test] fn t() { let got = f(1); similar_asserts::assert_eq!(got, 3); }"},
		{"shadowed assert_matches", "use other_crate::assert_matches;\n#[test] fn t() { let got = f(1); assert_matches!(got, Ok(_)); }"},
	}
	for _, c := range unbound {
		u := one(t, "lib.rs", c.src)
		got := valueByCall(t, u, "f")
		if len(u.Checks) != 0 || u.Widest() != CallExtent || !u.Reached(got) {
			t.Fatalf("%s: checks=%+v widest=%v reached=%v", c.name, u.Checks, u.Widest(), u.Reached(got))
		}
	}
}

func TestRustCrateLocalMacroForwarding(t *testing.T) {
	// Cross-file forwarding within the same crate.
	files := map[string]string{
		"Cargo.toml": "[package]\nname = \"demo\"\n",
		"src/macros.rs": `#[macro_export]
macro_rules! compare {
    ($x:expr, $y:expr) => { assert_eq!($x, $y); };
}
macro_rules! check_pred {
    ($x:expr) => { assert!($x); };
}`,
		"tests/t.rs": `use crate::compare as cmp;
#[test] fn t() {
    let got = f(1);
    compare!(got, 3);
    crate::compare!(got, 4);
    cmp!(got, 5);
    check_pred!(got == 6);
}`,
	}
	gotTests := tests(t, files)
	if len(gotTests) != 1 {
		t.Fatalf("expected 1 test, got %d", len(gotTests))
	}
	u := gotTests[0]
	if u.Incomplete() || len(u.Checks) != 4 {
		t.Fatalf("incomplete=%v reasons=%v checks=%+v", u.Incomplete(), u.Reasons, u.Checks)
	}
	for i, want := range []string{"3", "4", "5", "6"} {
		c := u.Checks[i]
		if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0].Name != "f" || c.Operands[1].Raw != want {
			t.Fatalf("check[%d]=%+v", i, c)
		}
	}
	if !slices.Contains(u.Dependencies, "src/macros.rs") {
		t.Fatalf("missing macro dependency: %v", u.Dependencies)
	}

	// Workspace boundary: a macro in crate A does not forward into crate B.
	ws := tests(t, map[string]string{
		"crates/a/Cargo.toml": "[package]\nname = \"a\"\n",
		"crates/a/src/lib.rs": `#[macro_export] macro_rules! compare { ($x:expr, $y:expr) => { assert_eq!($x, $y); }; }`,
		"crates/b/Cargo.toml": "[package]\nname = \"b\"\n",
		"crates/b/tests/t.rs": `#[test] fn t() { let got = f(1); compare!(got, 3); }`,
	})
	if len(ws) != 1 || len(ws[0].Checks) != 0 || ws[0].Widest() != CallExtent || !ws[0].Reached(valueByCall(t, ws[0], "f")) {
		t.Fatalf("workspace leak: %+v", ws)
	}

	// Countercases: multi-arm and token-transforming macro_rules! stay unknown calls reaching their operands.
	for _, rule := range []string{
		`($x:expr, $y:expr) => { assert_eq!($x, $y); }; () => {};`,
		`($x:expr, $y:expr) => { assert_eq!($x + 1, $y); };`,
	} {
		res := tests(t, map[string]string{
			"src/macros.rs": "macro_rules! compare { " + rule + " }",
			"tests/t.rs":    `#[test] fn t() { let got = f(1); compare!(got, 3); }`,
		})
		if len(res) != 1 {
			t.Fatalf("expected 1 test")
		}
		got := valueByCall(t, res[0], "f")
		if len(res[0].Checks) != 0 || res[0].Widest() != CallExtent || !res[0].Reached(got) {
			t.Fatalf("rule %s: checks=%v widest=%v reached=%v", rule, res[0].Checks, res[0].Widest(), res[0].Reached(got))
		}
	}

	// Countercase: untracked macro file is not followed.
	var idx Index
	_ = idx.Add("src/macros.rs", []byte(`macro_rules! compare { ($x:expr, $y:expr) => { assert_eq!($x, $y); }; }`))
	_ = idx.Add("tests/t.rs", []byte(`#[test] fn t() { let got = f(1); compare!(got, 3); }`))
	var untracked []*Test
	idx.Tests(map[string]bool{"tests/t.rs": true}, func(x *Test) { untracked = append(untracked, x) })
	if len(untracked) != 1 || len(untracked[0].Checks) != 0 || untracked[0].Widest() != CallExtent {
		t.Fatalf("untracked macro followed: %+v", untracked)
	}
}

func TestRustMatchLowering(t *testing.T) {
	// Positive: match on Result lowers cleanly into two paths, one checking Ok(v) and one failing on Err(_).
	ok := one(t, "lib.rs", `#[test] fn t() {
    match compute(1) {
        Ok(v) => { assert_eq!(v, 3); }
        Err(_) => { panic!("failed"); }
    }
}`)
	if ok.Incomplete() || len(ok.Operations) != 1 || len(ok.Checks) != 1 || ok.Checks[0].Operands[0].Name != "compute" {
		t.Fatalf("match ok: incomplete=%v ops=%d checks=%+v", ok.Incomplete(), len(ok.Operations), ok.Checks)
	}
	succ := 0
	for _, p := range ok.Paths {
		if p.IsSuccessful() {
			succ++
		}
	}
	if len(ok.Paths) != 2 || succ != 1 {
		t.Fatalf("match ok paths: %+v", ok.Paths)
	}

	// Control: an empty Err(_) arm produces a second successful path with no checks.
	swallow := one(t, "lib.rs", `#[test] fn t() {
    match compute(1) {
        Ok(v) => { assert_eq!(v, 3); }
        Err(_) => {}
    }
}`)
	if swallow.Incomplete() || len(swallow.Paths) != 2 || !swallow.IsPathSuccessful(swallow.Paths[0]) || !swallow.IsPathSuccessful(swallow.Paths[1]) {
		t.Fatalf("match swallow: incomplete=%v paths=%+v", swallow.Incomplete(), swallow.Paths)
	}

	// Positive: Option match with expression arms (no braces).
	opt := one(t, "lib.rs", `#[test] fn t() {
    let got = compute(1);
    match got {
        Some(v) => assert_eq!(v, 3),
        None => panic!("none"),
    }
}`)
	if opt.Incomplete() || len(opt.Checks) != 1 || len(opt.Paths) != 2 {
		t.Fatalf("match opt: incomplete=%v checks=%+v paths=%+v", opt.Incomplete(), opt.Checks, opt.Paths)
	}

	// Countercase: match with a guard stays a construct unknown with a reason at the match site.
	guarded := one(t, "lib.rs", `#[test] fn t() {
    match compute(1) {
        Ok(v) if v > 0 => { assert_eq!(v, 3); }
        _ => { panic!("failed"); }
    }
}`)
	if !guarded.Incomplete() || guarded.Widest() != ConstructExtent || !slices.Contains(guarded.Reasons, "unsupported control: match_expression") {
		t.Fatalf("match guard: widest=%v reasons=%v", guarded.Widest(), guarded.Reasons)
	}
	if site := guarded.ReasonSites["unsupported control: match_expression"]; site.Line != 2 {
		t.Fatalf("match guard site: %+v", site)
	}

	// Countercase: match with nested/struct pattern stays a construct unknown.
	nested := one(t, "lib.rs", `#[test] fn t() {
    match compute(1) {
        Ok(Some(v)) => { assert_eq!(v, 3); }
        _ => { panic!("failed"); }
    }
}`)
	if !nested.Incomplete() || nested.Widest() != ConstructExtent || !slices.Contains(nested.Reasons, "unsupported control: match_expression") {
		t.Fatalf("match nested: widest=%v reasons=%v", nested.Widest(), nested.Reasons)
	}
}
