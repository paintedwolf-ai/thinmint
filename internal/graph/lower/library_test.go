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
	g := rustLibraryTest(t, `mod math;
 #[test] fn verifies(){ let result = math::scale(2); assert_eq!(result,4); }`,
		`#[path="../src/math.rs"] mod utils;`,
		`pub fn scale(n: i32) -> i32 {
 debug_assert!(n > 0);
 #[cfg(test)] witness(n);
 n * 2
 }
 #[cfg(test)] fn witness(n:i32){assert_ne!(n,0);}`)
	if len(g.Checks) != 2 || g.Checks[0].Line != 6 || g.Checks[1].Span.Path != "src/lib.rs" {
		t.Fatalf("expected witness and caller, got %v", g.Checks)
	}
	if !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck && u.Site.Path == "src/math.rs" && u.Site.Line == 2 }) {
		t.Errorf("missing guard uncertainty in entered body: %v", g.Unknowns)
	}
}

func rustLibraryTest(t *testing.T, root, extra, body string) *graph.Test {
	t.Helper()
	surface := *st.Surface(t, "rs")
	surface.Unresolved = ""
	var trees []*syntax.Tree
	for _, file := range []struct{ path, source string }{{"src/lib.rs", root}, {"src/math.rs", body}, {"tests/entry.rs", extra}} {
		tree, err := syntax.Parse(file.path, &surface, []byte(file.source))
		if err != nil || len(tree.Losses()) != 0 {
			t.Fatalf("parse %s: %v", file.path, err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	p := resolve.New(trees, map[string][]byte{"Cargo.toml": []byte("[package]\nname='calc'\nedition='2021'")}, set, nil)
	tests, open, err := New(p, set, nil).File(trees[0])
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
