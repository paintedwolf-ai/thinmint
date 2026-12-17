package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
)

// deltaSurface writes the same checks in one adapter's syntax. Every check
// compares double(input) with an expected number, directly or via a local.
type deltaSurface struct {
	name, testPath, libPath string
	lib                     func(body string) string
	file                    func(tests map[string][]string) string
	check                   func(input, want int) string
	local                   func(name string, input, want int) []string
}

func joinTests(m map[string][]string, each func(name string, lines []string) string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(m)) {
		b.WriteString(each(name, m[name]))
	}
	return b.String()
}

var deltaSurfaces = []deltaSurface{
	{
		name: "go", testPath: "calc_test.go", libPath: "calc.go",
		lib: func(body string) string { return "package calc\n\nfunc Double(x int) int { return " + body + " }\n" },
		file: func(tests map[string][]string) string {
			return "package calc\n\nimport \"testing\"\n" + joinTests(tests, func(name string, lines []string) string {
				return "\nfunc Test" + strings.ToUpper(name[:1]) + name[1:] + "(t *testing.T) {\n\t" + strings.Join(lines, "\n\t") + "\n}\n"
			})
		},
		check: func(in, want int) string {
			return fmt.Sprintf("if Double(%d) != %d {\n\t\tt.Fatal(\"bad\")\n\t}", in, want)
		},
		local: func(n string, in, want int) []string {
			return []string{fmt.Sprintf("%s := Double(%d)", n, in), fmt.Sprintf("if %s != %d {\n\t\tt.Fatal(\"bad\")\n\t}", n, want)}
		},
	},
	{
		name: "python", testPath: "test_calc.py", libPath: "lib.py",
		lib: func(body string) string { return "def double(x):\n    return " + body + "\n" },
		file: func(tests map[string][]string) string {
			return "from lib import double\n" + joinTests(tests, func(name string, lines []string) string {
				return "\ndef test_" + name + "():\n    " + strings.Join(lines, "\n    ") + "\n"
			})
		},
		check: func(in, want int) string { return fmt.Sprintf("assert double(%d) == %d", in, want) },
		local: func(n string, in, want int) []string {
			return []string{fmt.Sprintf("%s = double(%d)", n, in), fmt.Sprintf("assert %s == %d", n, want)}
		},
	},
	jsSurface("javascript", "calc.test.js", "lib.js"),
	jsSurface("typescript", "calc.test.ts", "lib.ts"),
	jsSurface("tsx", "calc.test.tsx", "view.ts"),
	{
		name: "rust", testPath: "tests/calc.rs", libPath: "src/lib.rs",
		lib: func(body string) string { return "pub fn double(x: i32) -> i32 {\n    " + body + "\n}\n" },
		file: func(tests map[string][]string) string {
			return "use calc::double;\n" + joinTests(tests, func(name string, lines []string) string {
				return "\n#[test]\nfn " + name + "() {\n    " + strings.Join(lines, "\n    ") + "\n}\n"
			})
		},
		check: func(in, want int) string { return fmt.Sprintf("assert_eq!(double(%d), %d);", in, want) },
		local: func(n string, in, want int) []string {
			return []string{fmt.Sprintf("let %s = double(%d);", n, in), fmt.Sprintf("assert_eq!(%s, %d);", n, want)}
		},
	},
}

func jsSurface(name, testPath, libPath string) deltaSurface {
	module := "./" + strings.TrimSuffix(strings.TrimSuffix(libPath, ".js"), ".ts")
	return deltaSurface{
		name: name, testPath: testPath, libPath: libPath,
		lib: func(body string) string { return "export function double(x) {\n  return " + body + ";\n}\n" },
		file: func(tests map[string][]string) string {
			return "import { double } from \"" + module + "\";\n" + joinTests(tests, func(name string, lines []string) string {
				return "\ntest(\"" + name + "\", () => {\n  " + strings.Join(lines, "\n  ") + "\n});\n"
			})
		},
		check: func(in, want int) string { return fmt.Sprintf("expect(double(%d)).toBe(%d);", in, want) },
		local: func(n string, in, want int) []string {
			return []string{fmt.Sprintf("const %s = double(%d);", n, in), fmt.Sprintf("expect(%s).toBe(%d);", n, want)}
		},
	}
}

// Base and revised bodies, keyed by declaration. The expected counts are
// retained, added and removed.
func deltaCases(s deltaSurface) (base, revised map[string][]string, want map[string][3]int) {
	a, b, c := s.check(1, 2), s.check(2, 4), s.check(3, 6)
	base = map[string][]string{
		"add":     {a, b},
		"literal": {a, b},
		"reorder": {a, b},
		"rename":  append(s.local("got", 1, 2), b),
		"format":  {a, b},
		"same":    {a, b},
	}
	formatted := strings.ReplaceAll(a, "(1)", "( 1 )")
	revised = map[string][]string{
		"add":     {a, b, c},
		"literal": {a, s.check(2, 5)},
		"reorder": {b, a},
		"rename":  append(s.local("result", 1, 2), b),
		"format":  {commentLine(s.name), formatted, "", b},
		"same":    {a, b},
	}
	want = map[string][3]int{
		"add":     {2, 1, 0},
		"literal": {1, 1, 1},
		"reorder": {2, 0, 0},
		"rename":  {2, 0, 0},
		"format":  {2, 0, 0},
	}
	return
}

func commentLine(surface string) string {
	if surface == "python" {
		return "# reviewed"
	}
	return "// reviewed"
}

func deltaInventory(t *testing.T, at, base string) map[string]evaluation.Unit {
	t.Helper()
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(plan, engine.Options{At: at, Base: base, Severity: "low", All: true, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]evaluation.Unit{}
	for _, u := range r.Inventory {
		out[u.Path+" "+strings.ToLower(u.Declaration)] = u
	}
	return out
}

func unitKey(s deltaSurface, name string) string {
	switch s.name {
	case "go":
		return s.testPath + " test" + name
	case "python":
		return s.testPath + " test_" + name
	}
	return s.testPath + " " + name
}

func TestCheckDeltaCountsAcrossSurfaces(t *testing.T) {
	r := newFixtureRepo(t)
	files := func(tests func(deltaSurface) map[string][]string, lib string) map[string]string {
		m := map[string]string{"Cargo.toml": "[package]\nname = \"calc\"\n", "data.txt": lib}
		for _, s := range deltaSurfaces {
			m[s.testPath] = s.file(tests(s))
			m[s.libPath] = s.lib("x * 2")
		}
		return m
	}
	base := r.commit(files(func(s deltaSurface) map[string][]string { b, _, _ := deltaCases(s); return b }, "one\n"))
	// The revision edits tests and a tracked text fixture but no production source.
	testsOnly := r.commit(files(func(s deltaSurface) map[string][]string { _, v, _ := deltaCases(s); return v }, "two\n"))
	for _, s := range deltaSurfaces {
		t.Run(s.name, func(t *testing.T) {
			r.git("checkout", "--quiet", "--force", "--detach", testsOnly)
			withSource := r.commit(map[string]string{s.libPath: s.lib("x + x")})
			_, _, want := deltaCases(s)
			for at, sources := range map[string]bool{testsOnly: false, withSource: true} {
				units := deltaInventory(t, at, base)
				for name, counts := range want {
					u, ok := units[unitKey(s, name)]
					if !ok || u.Delta == nil {
						t.Fatalf("%s: no delta for %s in %v", s.name, name, units)
					}
					got := [3]int{u.Delta.Retained, u.Delta.Added, u.Delta.Removed}
					if got != counts || u.Delta.SourcesChanged != sources || !u.Delta.Complete {
						t.Errorf("%s %s: got %v sources=%v complete=%v, want %v sources=%v", s.name, name, got, u.Delta.SourcesChanged, u.Delta.Complete, counts, sources)
					}
				}
				// An unchanged declaration is selected only when its dependency
				// changed, and then it retains every check.
				if u, ok := units[unitKey(s, "same")]; ok && (u.Change != "dependency" || !sources || u.Delta == nil || u.Delta.Retained != 2 || u.Delta.Added+u.Delta.Removed != 0) {
					t.Errorf("%s: unchanged declaration selected as %q with %+v", s.name, u.Change, u.Delta)
				}
			}
		})
	}
}

func TestCheckDeltaRustInlineProduction(t *testing.T) {
	r := newFixtureRepo(t)
	lib := func(body, check string) map[string]string {
		return map[string]string{"src/lib.rs": "pub fn double(x: i32) -> i32 {\n    " + body + "\n}\n\n#[test]\nfn doubles() {\n    assert_eq!(double(1), 2);\n" + check + "}\n"}
	}
	base := r.commit(lib("x * 2", ""))
	testOnly := r.commit(lib("x * 2", "    assert_eq!(double(2), 4);\n"))
	production := r.commit(lib("x + x", "    assert_eq!(double(2), 4);\n"))
	for at, sources := range map[string]bool{testOnly: false, production: true} {
		u, ok := deltaInventory(t, at, base)["src/lib.rs doubles"]
		if !ok || u.Delta == nil || u.Delta.Retained != 1 || u.Delta.Added != 1 || u.Delta.SourcesChanged != sources {
			t.Errorf("at %s: want one retained, one added and sources_changed=%v, got %+v", at, sources, u.Delta)
		}
	}

	// Code outside test declarations in a Cargo integration test is test
	// support, not production source.
	support := func(helper, check string) map[string]string {
		return map[string]string{"tests/support.rs": "fn helper() -> i32 {\n    " + helper + "\n}\n\n#[test]\nfn helps() {\n    assert_eq!(helper(), 2);\n" + check + "}\n"}
	}
	before := r.commit(support("2", ""))
	helperOnly := r.commit(support("1 + 1", "    assert_ne!(helper(), 3);\n"))
	if u := deltaInventory(t, helperOnly, before)["tests/support.rs helps"]; u.Delta == nil || u.Delta.Added != 1 || u.Delta.SourcesChanged {
		t.Errorf("an integration test helper is not production source: %+v", u.Delta)
	}
}

func TestCheckDeltaRequiresReliablePairing(t *testing.T) {
	r := newFixtureRepo(t)
	test := "from lib import double\n\ndef test_one():\n    assert double(1) == 2\n"
	strong := test + "    assert double(2) == 4\n"
	base := r.commit(map[string]string{"lib.py": "def double(x):\n    return x * 2\n", "test_a.py": test, "test_b.py": test, "test_c.py": test + "\ndef test_two():\n    assert double(3) == 6\n"})
	r.git("mv", "test_a.py", "test_moved.py")
	r.git("mv", "test_c.py", "test_unique.py")
	moved := r.commit(map[string]string{"test_broken.py": "def test_broken(:\n"})
	units := deltaInventory(t, moved, base)
	if u := units["test_moved.py test_one"]; u.Change != "ambiguous" || u.Delta != nil {
		t.Errorf("a move with two identical origins must stay unpaired: %+v", u)
	}
	if u := units["test_unique.py test_two"]; u.Change != "moved" || u.Delta == nil || u.Delta.Retained != 1 || u.Delta.Added+u.Delta.Removed != 0 {
		t.Errorf("control: a unique whole-file move is paired with all checks retained: %+v", u)
	}

	// Parse loss anywhere in a file removes the delta for its declarations.
	clean := r.commit(map[string]string{"test_b.py": strong})
	broken := r.commit(map[string]string{"test_b.py": strong + "\ndef test_later(:\n"})
	if u := deltaInventory(t, clean, moved)["test_b.py test_one"]; u.Delta == nil || u.Delta.Added != 1 {
		t.Errorf("control: a clean strengthening has a delta: %+v", u)
	}
	if u := deltaInventory(t, broken, moved)["test_b.py test_one"]; u.Delta != nil {
		t.Errorf("parse loss must suppress the delta: %+v", u.Delta)
	}
}

func TestCheckDeltaMarksIncompleteSides(t *testing.T) {
	r := newFixtureRepo(t)
	head := "from lib import double\nfrom helpers import verify\n\ndef test_one():\n    assert double(1) == 2\n"
	base := r.commit(map[string]string{"lib.py": "def double(x):\n    return x * 2\n", "test_a.py": head, "test_b.py": head})
	child := r.commit(map[string]string{"test_a.py": head + "    assert double(2) == 4\n", "test_b.py": head + "    verify(double)\n    assert double(2) == 4\n"})
	units := deltaInventory(t, child, base)
	if u := units["test_a.py test_one"]; u.Delta == nil || !u.Delta.Complete {
		t.Errorf("control: fully modeled sides are complete: %+v", u.Delta)
	}
	if u := units["test_b.py test_one"]; u.Delta == nil || u.Delta.Complete || u.Delta.Added != 1 {
		t.Errorf("an unresolved helper call must mark counts incomplete: %+v", u.Delta)
	}
}

func TestBindingKeyFollowsValueAcrossRevisions(t *testing.T) {
	r := newFixtureRepo(t)
	lib := "def double(x):\n    return x * 2\n\ndef tag(text):\n    return str(text + '!')\n"
	base := r.commit(map[string]string{"lib.py": lib, "test_text.py": "from lib import double, tag\n\ndef test_text():\n    assert 'a' in tag('a')\n"})
	child := r.commit(map[string]string{"test_text.py": "from lib import double, tag\n\ndef test_text():\n    assert double(1) == 2\n    assert 'a' in tag('a')\n    assert 'b' in tag('b')\n"})
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	findings := func(at string) map[string][]engine.Finding {
		rep, err := engine.Scan(plan, engine.Options{At: at, Severity: "low", All: true})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]engine.Finding{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				out[f.Rule.ID] = append(out[f.Rule.ID], f)
			}
		}
		return out
	}
	before, after := findings(base), findings(child)
	persisting := ""
	for id := range before {
		if len(after[id]) > 0 {
			persisting = id
			break
		}
	}
	if persisting == "" {
		t.Fatalf("fixture needs a rule that reports on both revisions: before %v after %v", before, after)
	}
	old := before[persisting][0]
	var keys, nodes []string
	for _, f := range after[persisting] {
		keys, nodes = append(keys, f.BindingKey), append(nodes, f.Binding)
	}
	if old.BindingKey == "" || !strings.Contains(strings.Join(keys, " "), old.BindingKey) {
		t.Errorf("%s: binding key %q not found after an unrelated insertion: %v", persisting, old.BindingKey, keys)
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Errorf("control: distinct values must have distinct keys: %v", keys)
	}
	if strings.Contains(strings.Join(nodes, " "), old.Binding) {
		t.Logf("node binding %s happened to survive; the key does not depend on it", old.Binding)
	}
}
