package main

import (
	"fmt"

	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Each pair changes the premise of one rule. Other rules are free to match
// either side, including at assertion scope inside an otherwise strong test.
type rulePair struct {
	id, path, base, weak, control string
}

func pythonCase(body string) string {
	return "from lib import bump, tag, enable, allowed, choose\n\ndef test_case():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
}
func example(id, weak, control string) rulePair {
	return rulePair{id, "test_" + id + ".py", "", pythonCase(weak), pythonCase(control)}
}
func rulePairs() []rulePair {
	revision := func(id, base, weak, control string) rulePair {
		c := example(id, weak, control)
		// Keep semantically identical revision controls in the direct edit set.
		c.base = strings.Replace(pythonCase(base), "def test_case", "def  test_case", 1)
		return c
	}
	family := func(id, first, weak, control string) rulePair {
		c := example(id, first, first)
		c.weak += "\ndef test_second():\n    " + weak + "\n"
		c.control += "\ndef test_second():\n    " + control + "\n"
		return c
	}
	pairs := []rulePair{
		family("T647", "assert allowed(2)==True", "assert allowed(3)==True", "assert allowed(0)==False"),
		family("T648", "assert bump(2)>0", "assert bump(3)>0", "assert bump(3)==4"),
		{"T649", "test_ignored.py", "", "import pytest\nfrom lib import choose\n@pytest.mark.parametrize('a',[2,3])\ndef test_ignored(a):\n    assert choose(1,a)==1\n", "import pytest\nfrom lib import choose\n@pytest.mark.parametrize('a',[2,3])\ndef test_ignored(a):\n    assert choose(a,1)==a\n"},
		{"T650", "lookup.test.ts", "", `test('same',()=>{const a=root.querySelector("a");expect(root.querySelector("a")).toBe(a)})`, `test('same',()=>{const a=root.querySelector("a");expect(a).not.toBeNull();expect(root.querySelector("a")).toBe(a)})`},
		example("T606", "x=3\nassert bump(x) == x+1", "x=3\nassert bump(x) == 4"),
		example("T101", "assert 'return' in Path('lib.py').read_text()", "assert 'return' in Path('missing.py').read_text()"),
		example("T103", "assert tag('a')", "assert tag('a') == 'a!'"),
		example("T201", "assert 'a' in output", "assert output == 'a!'"),
		example("T203", "assert 'a' in tag('a')", "assert tag('a') == 'a!'"),
		example("T607", "xs=[1,2]\nassert 1 in xs", "xs=[1,2]\nassert bump(1) in xs"),
		example("T614", "a=1\nx=bump(a)\nassert a==1", "a=1\nx=bump(a)\nassert x==2"),
		example("T202", "x=tag('a')\nassert x\nassert 'a' in x", "x=tag('a')\nassert x\nassert 'b' in tag('b')"),
		example("T310", "assert bump(1) == 2\nassert 'red' in tag('red')", "assert bump(1) == 2\nassert 'red!' in tag('red')"),
		example("T301", "assert 'red' in tag('red')", "assert 'red!' in tag('red')"),
		example("T302", "assert bump(1) == bump(1)", "assert bump(1) == 2"),
		example("T306", "x=tag('a')\nassert 'bad' not in x", "x=tag('a')\nassert 'bad' not in x\nassert 'a' in x"),
		example("T307", "assert 're' in tag('red')", "assert 'ed!' in tag('red')"),
		family("T308", "assert bump(1) < 3", "assert bump(2) > 1", "assert bump(2) > 2"),
		family("T402", "assert bump(1) == 2", "assert bump(1) == 2", "assert bump(2) == 3"),
		family("T403", "assert bump(1) > 0", "assert bump(2) > 0", "assert bump(2) > 2"),
		example("T404", "x=len(items)\nassert x == x", "x=len(items)\nassert x == 2"),
		example("T405", "assert 3 == 3", "assert bump(2) == 3"),
		example("T406", "x=len(items)\ny=x\nassert x == y", "x=len(items)\ny=len(others)\nassert x == y"),
		example("T407", "assert '' in str(data)", "assert 'x' in str(data)"),
		revision("T501", "assert bump(1) == 2", "assert bump(1) > 0", "assert bump(1) == 2"),
		revision("T502", "assert bump(1) == 2", "x=bump(1)", "x=bump(1)\nassert x == 2"),
		{"T503", "test_T503.py", "import pytest\n" + strings.Replace(pythonCase("assert bump(1) == 2"), "def test_case", "def  test_case", 1), "import pytest\n" + pythonCase("pytest.skip()\nassert bump(1) == 2"), "import pytest\n" + pythonCase("assert bump(1) == 2")},
		revision("T504", "assert bump(1) == 2\nassert bump(2) == 3", "assert bump(1) == 2", "assert bump(1) == 2\nassert bump(3) == 4"),
		revision("T651", "x=bump(1)\nassert x == 2", "x=bump(1)\nassert x == x", "x=bump(1)\nassert x == 2"),
		revision("T652", "assert bump(1) == 2", "if muted:\n    return\nassert bump(1) == 2", "if False:\n    return\nassert bump(1) == 2"),
		revision("T653", "assert bump(1) > 1", "assert bump(1) >= 1", "assert bump(1) > 1"),
		example("T601", "x=bump(1)\nassert x+1 == x+1", "x=bump(1)\nassert x+1 == x+1\nassert x == 2"),
		example("T602", "mock.return_value = 'ready'\nassert mock() == 'ready'", "mock.return_value = 'ready'\nassert mock() == 'ready'\nmock.assert_called_once()"),
		{"T603", "field.test.ts", "", "test('a',()=>{const x={id:3};expect(x.id).toBe(3)})", "test('a',()=>{const x={id:3};expect(x.id).toBe(ref.id)})"},
		{"T604", "id_test.go", "", "package p\nfunc TestID(t *testing.T){x:=\"x\";if x!=string([]byte(x)){t.Fatal()}}", "package p\nfunc TestID(t *testing.T){x:=\"x\";if x!=string([]byte(\"y\")){t.Fatal()}}"},
		example("T605", "assert bump(1) == bump(1)", "assert bump(1) == 2"),
		example("T611", "x=bump(1)\nassert status == 2", "x=bump(1)\nassert x == 2"),
		example("T612", "x=bump(1)\nx=2\nassert x == 2", "x=bump(1)\nassert x == 2\nx=2"),
		example("T613", "assert enable(obj) == True", "assert enable(obj) == True\nassert obj.active == True"),
		example("T621", "for item in rows:\n    assert item", "assert rows\nfor item in rows:\n    assert item"),
		example("T622", "if ready:\n    assert status", "if ready:\n    assert status\nelse:\n    assert blocked"),
		example("T623", "x=bump(1)\nif x == 0:\n    return\nassert x == 2", "x=bump(1)\nif muted:\n    return\nassert x == 2"),
		example("T624", "try:\n    assert False\nexcept AssertionError:\n    pass", "try:\n    assert False\nexcept AssertionError:\n    raise"),
		example("T631", "x=bump(1)\nassert x > 1\nassert x >= 2", "x=bump(1)\nassert x > 1\nassert x >= 1"),
		example("T632", "x=bump(1)\nassert x > 1\nassert x >= 1", "x=bump(1)\nassert x > 1\nassert x < 3"),
		example("T633", "x=bump(1)\nassert x > 1", "x=bump(1)\nassert x > 1\nassert x == 2"),
		{"T641", "rows.test.js", "", "test.each([[1,2],[3,4]])('case',(a,b)=>{expect(a).toBe(2)})", "test.each([[1,2],[3,4]])('case',(a,b)=>{expect(a).toBe(b)})"},
		family("T642", "assert bump(1) == 2", "assert bump(1) == 2", "assert bump(2) == 3"),
		family("T643", "assert bump(1) > 0", "assert bump(2) > 0", "assert bump(2) > 2"),
		family("T644", "assert bump(1) >= 0", "assert bump(2) >= 0", "assert bump(2) == 3"),
	}
	pairs = append(pairs, universalPairs()...)
	pairs = append(pairs, collectivePairs()...)
	pairs = append(pairs, circularPairs()...)
	pairs = append(pairs, observationPairs()...)
	pairs = append(pairs, sequencePairs()...)

	pairs = append(pairs, textPairs()...)

	// Exercise the same bypass across adapters, including declaration discovery.
	loop := func(path, source, guard string) {
		pairs = append(pairs, rulePair{"T621", path, "", fmt.Sprintf(source, ""), fmt.Sprintf(source, guard)})
	}
	loop("rows_test.go", `package p
func TestRows(t *testing.T){ rows:=fetch(); %s for _,row:=range rows{if row==nil{t.Fatal()}} }`, "if len(rows)==0{t.Fatal()};")
	loop("lib.rs", `#[test] fn rows(){let rows=fetch(); %s for row in rows{assert!(row.valid());}}`, "assert_ne!(rows.len(),0);")
	for _, ext := range []string{"js", "ts", "tsx"} {
		loop("rows_loop.test."+ext, `test("rows",()=>{const rows=fetch(); %s for(const row of rows){expect(row).toBeTruthy();}})`, "expect(rows.length).toBeGreaterThan(0);")
	}
	return pairs
}

// Replay selected witnesses against both the passing and distinguishing checks.
func checkRuleEvidence(t *testing.T, c rulePair, f engine.Finding) {
	t.Helper()
	if f.Span.Path != c.path || f.Span.Start < 0 || f.Span.End <= f.Span.Start || f.Span.End > len(c.weak)+1 {
		t.Fatalf("invalid source span: %+v", f.Span)
	}
	if f.Witness == nil || !slices.ContainsFunc(f.Proof, func(s query.Step) bool { return s.Truth == query.True }) {
		t.Fatalf("missing evidence: %+v", f)
	}
	x := f.Witness.Value
	switch c.id {
	case "T301", "T307":
		if f.Witness.Type != "text" || x != "red" {
			t.Errorf("not the unchanged input: %+v", f.Witness)
		}
	case "T306":
		if f.Witness.Type != "text" || x != "" {
			t.Errorf("not empty: %+v", f.Witness)
		}
	case "T308", "T501", "T653":
		n, err := strconv.Atoi(x)
		if err != nil || f.Witness.Type != "number" {
			t.Fatalf("invalid numeric witness: %+v", f.Witness)
		}
		replays := map[string]bool{
			"T308": n < 3 && n > 1,
			"T501": n > 0 && n != 2,
			"T653": n == 1,
		}
		if !replays[c.id] {
			t.Errorf("witness fails replay: %d", n)
		}
	}
}

func TestBuiltinRulePairs(t *testing.T) {
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	exerciseRulePairs(t, p, rulePairs())
}

func exerciseRulePairs(t *testing.T, p *query.Plan, pairs []rulePair) {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	// Hooks may export GIT_DIR and GIT_INDEX_FILE pointing outside this fixture.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, b)
		}
	}
	write := func(path, src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "--template=")
	write("lib.py", `def bump(n):
    return n+1

def tag(text):
    return str(text+'!')

def allowed(n):
    return n!=0

def below(x,y):
    return x<y

def capped(x,y):
    if x<y:
        return x
    return y

def choose(a,b):
    return a

def enable(obj):
    obj.active=True
    return True
`)

	for _, c := range pairs {
		base := c.base
		if base == "" {
			base = c.control
		}
		write(c.path, base)
	}
	git("add", ".")
	git("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	for _, weak := range []bool{true, false} {
		for _, c := range pairs {
			src := c.control
			if weak {
				src = c.weak
			}
			write(c.path, src)
		}
		git("add", ".")
		// Scope static controls to this checkout without comparing unrelated
		// example families across files.
		full, err := engine.Scan(p, engine.Options{Paths: []string{"."}, Severity: "low", Diagnostics: true, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Run.Warnings) > 0 || full.Run.Truncated > 0 || full.Run.Unresolved > 0 || len(full.Run.Unknowns.Extents) > 0 || len(full.Run.Unknowns.Causes) > 0 {
			t.Fatalf("incomplete: %+v", full.Run)
		}
		report, err := engine.Scan(p, engine.Options{Severity: "low", Base: "HEAD", Diagnostics: true, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Run.Warnings) > 0 || report.Run.Truncated > 0 || report.Run.Unresolved > 0 || len(report.Run.Unknowns.Extents) > 0 || len(report.Run.Unknowns.Causes) > 0 {
			for _, u := range report.Diagnostics {
				if u.Unresolved {
					t.Log(u.Declaration.Path)
				}
			}
			t.Fatalf("incomplete: %+v", report.Run)
		}
		for _, c := range pairs {
			t.Run(fmt.Sprintf("%s/%s/weak=%v", c.id, c.path, weak), func(t *testing.T) {
				selected := report
				if c.base == "" {
					selected = full
				}
				if !slices.ContainsFunc(selected.Diagnostics, func(u engine.Diagnostic) bool { return u.Declaration.Path == c.path }) {
					t.Fatalf("test not analyzed: %s", c.path)
				}
				var hits []string
				found := false
				for _, g := range selected.Groups {
					if g.Declaration.Path != c.path {
						continue
					}
					for _, f := range g.Findings {
						hits = append(hits, f.Rule.ID)
						if f.Rule.ID != c.id {
							continue
						}
						found = true
						checkRuleEvidence(t, c, f)
					}
				}
				if found != weak {
					t.Errorf("matches=%v", hits)
				}
			})
		}
	}
}

func TestScalarRulesAdmitsPolarityAndControls(t *testing.T) {
	files := map[string]string{
		"prod.py": `def tag(text):
    return str(text + "!")
`,
		"test_scalar_admits.py": `from prod import tag

def test_t306_pos():
    out = tag("a")
    assert "bad" not in out

def test_t306_ctrl_same_val_second_check():
    out = tag("a")
    assert "bad" not in out
    assert "a!" in out

def test_t306_ctrl_unrelated_assertion():
    out = tag("a")
    assert "bad" not in out
    assert tag("b") == "b!"

def test_t306_unknown_helper():
    out = tag("a")
    assert "bad" not in out
    unknown_check(out)

def test_t301_pos():
    assert "red" in tag("red")

def test_t301_ctrl_same_val_second_check():
    out = tag("red")
    assert "red" in out
    assert out == "red!"

def test_t301_ctrl_unrelated_assertion():
    assert "red" in tag("red")
    assert tag("blue") == "blue!"

def test_t301_unknown_dynamic(x):
    assert "red" in tag(x)

def test_t307_pos():
    assert "re" in tag("red")

def test_t307_ctrl_transformed():
    assert "ed!" in tag("red")

def test_t307_ctrl_same_val_second_check():
    out = tag("red")
    assert "re" in out
    assert out == "red!"

def test_t307_ctrl_unrelated_assertion():
    assert "re" in tag("red")
    assert tag("blue") == "blue!"

def test_t307_unknown_helper():
    out = tag("red")
    assert "re" in out
    unknown_check(out)
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T301", "T306", "T307"}, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 13 {
		t.Fatalf("expected 13 discovered tests, got %d", r.Run.Tests)
	}

	type wantHit struct {
		rule  string
		wType string
		wVal  string
		line  int
	}
	expectedHits := map[string]wantHit{
		"test_t306_pos": {"T306", "text", "", 5},
		"test_t301_pos": {"T301", "text", "red", 23},
		"test_t307_pos": {"T307", "text", "red", 38},
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			want, ok := expectedHits[g.Test]
			if !ok || f.Rule.ID != want.rule {
				t.Fatalf("unexpected finding %s on %s: %+v", f.Rule.ID, g.Test, f)
			}
			if f.Witness == nil || f.Witness.Type != want.wType || f.Witness.Value != want.wVal {
				t.Fatalf("%s (%s): got witness %+v, want {%s %q}", g.Test, f.Rule.ID, f.Witness, want.wType, want.wVal)
			}
			if f.Span.Path != "test_scalar_admits.py" || f.Span.Line != want.line {
				t.Fatalf("%s (%s): got span %s:%d, want test_scalar_admits.py:%d", g.Test, f.Rule.ID, f.Span.Path, f.Span.Line, want.line)
			}
			seen[g.Test]++
		}
	}
	for name := range expectedHits {
		if seen[name] != 1 {
			t.Fatalf("expected exactly 1 finding for %s, got %d", name, seen[name])
		}
	}

	checks := []struct {
		rule string
		test string
		want query.Truth
	}{
		{"T306", "test_t306_pos", query.True},
		{"T306", "test_t306_ctrl_same_val_second_check", query.False},
		{"T306", "test_t306_ctrl_unrelated_assertion", query.False},
		{"T306", "test_t306_unknown_helper", query.Unknown},
		{"T301", "test_t301_pos", query.True},
		{"T301", "test_t301_ctrl_same_val_second_check", query.False},
		{"T301", "test_t301_ctrl_unrelated_assertion", query.False},
		{"T301", "test_t301_unknown_dynamic", query.Unknown},
		{"T307", "test_t307_pos", query.True},
		{"T307", "test_t307_ctrl_transformed", query.False},
		{"T307", "test_t307_ctrl_same_val_second_check", query.False},
		{"T307", "test_t307_ctrl_unrelated_assertion", query.False},
		{"T307", "test_t307_unknown_helper", query.Unknown},
	}
	for _, tc := range checks {
		why, err := engine.ExplainRule(p, engine.Options{Workers: 1}, tc.rule, "test_scalar_admits.py::"+tc.test)
		if err != nil {
			t.Fatalf("ExplainRule(%s, %s): %v", tc.rule, tc.test, err)
		}
		if len(why.Bindings) == 0 {
			t.Fatalf("%s/%s: no bindings", tc.rule, tc.test)
		}
		got := why.Bindings[0].Truth
		for _, b := range why.Bindings[1:] {
			if b.Truth == query.True || (got == query.False && b.Truth == query.Unknown) {
				got = b.Truth
			}
		}
		if got != tc.want {
			t.Fatalf("%s/%s: got truth=%s (bindings=%+v), want %s", tc.rule, tc.test, got, why.Bindings, tc.want)
		}
	}
}
