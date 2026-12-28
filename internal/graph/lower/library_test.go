package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestSharedModuleAssertions(t *testing.T) {
	for _, c := range []struct {
		name, module, other           string
		checked, possible, production bool
	}{
		{"library", "mod math;", "", false, false, true},
		{"helper", "#[cfg(test)] mod math;", "", true, false, false},
		{"shared", "mod math;", `#[path="../src/math.rs"] mod utils;`, false, true, false},
		{"alternative", `#[cfg(unix)] #[path="math.rs"] mod math; #[cfg(all(test,not(unix)))] #[path="math.rs"] mod other;`, "", false, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := c.module + `
#[cfg(all(test, unix))] mod tests {
 #[test] fn verify() { let n = super::math::scale(4); assert_eq!(n, 8); }
}`
			g := rustLibraryTest(t, root, c.other, `pub fn scale(n: i32) -> i32 { debug_assert!(n > 0); n * 2 }`)
			var paths []string
			for _, check := range g.Checks {
				paths = append(paths, check.Span.Path)
			}
			if slices.Contains(paths, "src/math.rs") != c.checked || !slices.Contains(paths, "src/lib.rs") {
				t.Errorf("check paths %v", paths)
			}
			if slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck }) != c.possible {
				t.Errorf("unexpected check uncertainty %v", g.Unknowns)
			}
			if len(g.Operations) != 1 || g.Operations[0].Target == "" {
				t.Fatalf("expected one resolved call, got %v", g.Operations)
			}
			op := g.Operations[0]
			if op.Production != c.production || op.MayBeProduction == c.production || op.Total {
				t.Errorf("operation production %v, possible %v, total %v", op.Production, op.MayBeProduction, op.Total)
			}
		})
	}
}

func TestUnguardedTestHelper(t *testing.T) {
	g := branchTest(t, "rs", "case.rs", `fn verify(v:i32) { assert_eq!(v,4); }
 #[test] fn caller() { verify(2+2); }`)
	if len(g.Checks) != 1 || g.Checks[0].Line != 1 {
		t.Errorf("helper checks %v", g.Checks)
	}
}

func TestLibraryBodyAndTestHelper(t *testing.T) {
	const root = `mod math;
 #[test] fn verifies(){ let result = math::scale(2); assert_eq!(result,4); }`
	const body = `pub fn scale(n: i32) -> i32 {
 debug_assert!(n > 0);
 #[cfg(test)] witness(n);
 n * 2
 }
 #[cfg(test)] fn witness(n:i32){assert_ne!(n,0);}
 `
	for _, c := range []struct {
		name, extra, attribute string
		uncertain              bool
	}{
		{"ordinary library", "", "", false},
		{"possible sibling test", "", "#[custom]", true},
		{"two targets", `#[path="../src/math.rs"] mod utils;`, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := rustLibraryTest(t, root, c.extra, body+c.attribute+" fn sibling() {}")
			if len(g.Checks) != 2 || g.Checks[0].Path != "src/math.rs" || g.Checks[0].Line != 6 || g.Checks[1].Path != "src/lib.rs" || g.Checks[1].Line != 2 {
				t.Fatalf("expected witness and caller, got %v", g.Checks)
			}
			if !slices.ContainsFunc(g.Operations, func(op *graph.Operation) bool {
				return op.Path == "src/lib.rs" && op.Line == 2 && op.Target != "" && op.Production != c.uncertain && op.MayBeProduction == c.uncertain
			}) {
				t.Errorf("expected resolved scale call with production uncertainty %v", c.uncertain)
			}
			gap := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.MayCheck && u.Site.Path == "src/math.rs" && u.Site.Line == 2
			})
			if gap != c.uncertain {
				t.Errorf("guard uncertainty %v, want %v", gap, c.uncertain)
			}
		})
	}
}

func rustLibraryTest(t *testing.T, root, extra, body string) *graph.Test {
	t.Helper()
	return rustTargetTest(t, "[package]\nname='calc'\nedition='2021'", []rustFile{{"src/lib.rs", root}, {"src/math.rs", body}, {"tests/entry.rs", extra}})
}

type rustFile struct{ path, source string }

func rustTargetTest(t *testing.T, manifest string, files []rustFile) *graph.Test {
	t.Helper()
	surface := st.Surface(t, "rs")
	var trees []*syntax.Tree
	for _, file := range files {
		tree, err := syntax.Parse(file.path, surface, []byte(file.source))
		if err != nil || len(tree.Losses()) != 0 {
			t.Fatalf("parse %s: %v", file.path, err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	p := resolve.New(trees, map[string][]byte{"Cargo.toml": []byte(manifest)}, set, nil)
	tests, open, err := New(p, set, nil).File(trees[0], graph.FileLimit)
	if err != nil || len(open) > 0 || len(tests) != 1 {
		t.Fatalf("tests %d open %d error %v", len(tests), len(open), err)
	}
	return tests[0]
}

func TestSharedGuardCompletion(t *testing.T) {
	for _, c := range []struct {
		name, source string
		exits        bool
	}{
		{"always passes", "assert!(true);", false},
		{"runtime guard", "assert!(n>0);", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := rustLibraryTest(t, `mod math;
   #[cfg(test)] fn helper() { math::verify(1); }
   #[test] fn exercises() { helper(); assert_eq!(1,1); }`,
				`#[path="../src/math.rs"] mod other;`,
				"pub fn verify(n:i32){ guard(n); } fn guard(n:i32){"+c.source+"}")
			if len(g.Checks) != 1 || g.Checks[0].Line != 3 {
				t.Errorf("caller checks %v", g.Checks)
			}
			if !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Site.Line == 2 && u.MayCheck && u.MayExit == c.exits && u.Call != nil && u.Call.Target != ""
			}) {
				for _, u := range g.Unknowns {
					t.Logf("gap %+v", u)
				}
				t.Fatal("missing check uncertainty at the resolved call with expected exit")
			}
		})
	}
}

func TestIntegrationHelperRole(t *testing.T) {
	for _, tc := range []struct {
		guard    string
		possible bool
	}{{"", true}, {"#[cfg(test)]", false}} {
		g := rustTargetTest(t, "[package]\nname='shop'\nversion='0.1.0'\nedition='2021'", []rustFile{
			{"tests/a_test.rs", tc.guard + `
fn compute(x: i32) -> i32 { x }
#[test]
fn a() {
    compute(1);
}`},
			{"src/lib.rs", "pub fn compute(x: i32) -> i32 { x + 1 }"},
		})
		if len(g.Operations) != 1 || g.Operations[0].Target == "" || g.Operations[0].Summary == nil || g.Operations[0].Summary.Path != "tests/a_test.rs" {
			t.Fatalf("guard %q: expected a resolved local call, got %v", tc.guard, g.Operations)
		}
		if op := g.Operations[0]; op.Production || op.MayBeProduction != tc.possible {
			t.Errorf("guard %q: production %t, possible %t", tc.guard, op.Production, op.MayBeProduction)
		}
	}
}

func TestConventionalLibraryCall(t *testing.T) {
	const pkg = "[package]\nname='shop'\nversion='0.1.0'\n"
	const source = "pub fn total(count: i32) -> i32 { count * 2 }"
	const check = "extern crate shop;\nuse shop::total;\n#[test] fn price() { assert_eq!(total(3), 6); }"
	for _, c := range []struct {
		name, settings, path string
		known                bool
	}{
		{"default", "", "src/lib.rs", true},
		{"manual binary", "edition='2015'\n[[bin]]\nname='shop'", "src/lib.rs", true},
		{"inherited", "edition.workspace=true", "src/lib.rs", true},
		{"disabled", "autolib=false", "src/lib.rs", false},
		{"unread edition", "edition.workspace=false", "src/lib.rs", false},
		{"missing root", "", "src/amount.rs", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := rustTargetTest(t, pkg+c.settings, []rustFile{
				{"tests/price.rs", check},
				{c.path, source},
				{"src/main.rs", "fn main() {}"},
			})
			if len(g.Operations) != 1 {
				t.Fatalf("expected the price call, got %v", g.Operations)
			}
			op := g.Operations[0]
			if op.Production != c.known {
				t.Errorf("production %t, want %t", op.Production, c.known)
			}
			if c.known {
				if op.Target == "" || op.Summary == nil || op.Summary.Path != "src/lib.rs" {
					t.Errorf("missing library target: %+v", op)
				}
			} else if op.Summary != nil || !op.Unknown {
				t.Errorf("expected unresolved call: %+v", op)
			}
		})
	}
}

func TestNestedLibraryImport(t *testing.T) {
	const pkg = "[package]\nname='shop'\nversion='0.1.0'\n"
	const local = "mod shop {pub fn total(x:i32)->i32{x+2}}\n"
	const body = "use shop::total; #[test] fn price(){assert_eq!(total(2),4);}"
	for _, c := range []struct {
		name, edition, root, nested string
		known                       bool
	}{
		{"root module", "", local, "", false},
		{"inherited", "edition.workspace=true", local, "", false},
		{"competing modules", "edition='2015'", local, local, false},
		{"same library", "edition='2015'", "extern crate shop;", "", true},
		{"extern prelude", "edition='2021'", "", "", true},
		{"modern local", "edition='2021'", local, "", true},
		{"modern wildcard", "edition='2024'", "use proptest::prelude::*;", "", true},
		{"inherited wildcard", "edition.workspace=true", "use proptest::prelude::*;", "", true},
	} {
		for _, separate := range []bool{false, true} {
			files := []rustFile{
				{"tests/price.rs", c.root + "mod nested {" + c.nested + body + "}"},
				{"src/lib.rs", "pub fn total(x:i32)->i32{x*2}"},
			}
			if separate {
				files[0] = rustFile{"tests/price/nested.rs", c.nested + body}
				files = append(files, rustFile{"tests/price/main.rs", c.root + "mod nested;"})
			}
			g := rustTargetTest(t, pkg+c.edition, files)
			if len(g.Operations) != 1 {
				t.Fatalf("%s in %s: expected one call, got %v", c.name, files[0].path, g.Operations)
			}
			op := g.Operations[0]
			assumed := slices.ContainsFunc(g.Assumed, func(a graph.Assumption) bool {
				return a.Name == "shop" && a.Reason == string(resolve.ImportLacks)
			})
			if assumed != (c.name == "inherited wildcard") {
				t.Errorf("%s in %s: unexpected import assumptions: %v", c.name, files[0].path, g.Assumed)
			}
			if c.known {
				if !op.Production || op.Summary == nil || op.Summary.Path != "src/lib.rs" {
					t.Errorf("%s in %s: missing library call: %+v", c.name, files[0].path, op)
				}
			} else if op.Production || op.Summary != nil || !op.Unknown {
				t.Errorf("%s in %s: disputed package call: %+v", c.name, files[0].path, op)
			}
		}
	}
}

func TestRustInherentAccess(t *testing.T) {
	for _, c := range []struct {
		name, visibility string
		visible          bool
	}{
		{"private", "", false},
		{"owner", "pub(self)", false},
		{"parent", "pub(super)", false},
		{"named scope", "pub(in crate::outer)", false},
		{"crate", "pub(crate)", true},
		{"public", "pub", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := `mod outer {
    pub mod data {
        pub struct A { pub n: i32 }
        impl A { ` + c.visibility + ` fn verify(&self) { assert_eq!(1, 1); } }
    }
}
trait Check { fn verify(&self); }
impl<T> Check for T { fn verify(&self) { assert!(false); } }
use outer::data::A;
#[test] fn sample() {
    let a = A { n: 1 };
    a.verify();
}`
			g := branchTest(t, "rs", "tests/case.rs", src)
			if c.visible {
				if len(g.Checks) != 1 || g.Checks[0].Line != 4 {
					t.Fatalf("expected the inherent check, got %v, gaps %v", g.Checks, g.Unknowns)
				}
			} else if len(g.Checks) != 0 || !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Site.Line == 11 && u.MayCheck
			}) {
				t.Fatalf("expected open dispatch at the call, got %v, gaps %v", g.Checks, g.Unknowns)
			}
		})
	}
}
