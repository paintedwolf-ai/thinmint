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
	return "from unittest.mock import Mock\n\nfrom lib import bump, tag, enable, allowed, choose, scale\n\ndef test_case():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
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
		family("T648", "assert scale(2,1)==2", "assert scale(3,1)==3", "assert scale(3,2)==6"),
		example("T606", "x=3\nassert bump(x) == x+1", "x=3\nassert bump(x) == 4"),
		example("T614", "a=1\nx=bump(a)\nassert a==1", "a=1\nx=bump(a)\nassert x==2"),
		example("T306", "x=tag('a')\nassert 'bad' not in x", "x=tag('a')\nassert 'bad' not in x\nassert 'a' in x"),
		example("T307", "assert 're' in tag('red')", "assert 'ed!' in tag('red')"),
		{"T307", "test_whole_input.py", "", pythonCase("assert 'red' in tag('red')"), pythonCase("assert 'red!' in tag('red')")},
		{"T307", "test_other_check.py", "", pythonCase("assert bump(1) == 2\nassert 'red' in tag('red')"), pythonCase("assert bump(1) == 2\nassert 'red!' in tag('red')")},
		{"T307", "test_edge.py", "", pythonCase("assert tag('red').startswith('red')"), pythonCase("assert tag('red').endswith('red!')")},
		family("T308", "assert bump(1) < 3", "assert bump(2) > 1", "assert bump(2) > 2"),
		example("T404", "x=len(items)\nassert x == x", "x=len(items)\nassert x == 2"),
		example("T405", "assert 3 == 3", "assert bump(2) == 3"),
		example("T406", "x=len(items)\ny=x\nassert x == y", "x=len(items)\ny=len(others)\nassert x == y"),
		revision("T501", "assert bump(1) == 2", "assert bump(1) > 0", "assert bump(1) == 2"),
		revision("T502", "assert bump(1) == 2", "x=bump(1)", "x=bump(1)\nassert x == 2"),
		{"T503", "test_T503.py", "import pytest\n" + strings.Replace(pythonCase("assert bump(1) == 2"), "def test_case", "def  test_case", 1), "import pytest\n" + pythonCase("pytest.skip()\nassert bump(1) == 2"), "import pytest\n" + pythonCase("assert bump(1) == 2")},
		revision("T504", "assert bump(1) == 2\nassert bump(2) == 3", "assert bump(1) == 2", "assert bump(1) == 2\nassert bump(3) == 4"),
		revision("T651", "x=bump(1)\nassert x == 2", "x=bump(1)\nassert x == x", "x=bump(1)\nassert x == 2"),
		revision("T652", "assert bump(1) == 2", "if muted:\n    return\nassert bump(1) == 2", "if False:\n    return\nassert bump(1) == 2"),
		revision("T653", "assert bump(1) > 1", "assert bump(1) >= 1", "assert bump(1) > 1"),
		example("T602", "mock = Mock()\nmock.return_value = 'ready'\nassert mock() == 'ready'", "mock = Mock()\nmock.return_value = 'ready'\nassert mock() == 'ready'\nmock.assert_called_once()"),
		// T603 retired.
		example("T605", "assert bump(1) == bump(1)", "assert bump(1) == 2"),
		example("T612", "x=bump(1)\nx=2\nassert x == 2", "x=bump(1)\nassert x == 2\nx=2"),
		example("T613", "assert enable(obj) == True", "assert enable(obj) == True\nassert obj.active == True"),
		example("T621", "for item in rows:\n    assert item", "assert rows\nfor item in rows:\n    assert item"),
		example("T622", "x=bump(1)\nif x:\n    assert x == 2", "x=bump(1)\nif x:\n    assert x == 2\nelse:\n    assert blocked"),
		example("T623", "x=bump(1)\nif x == 0:\n    return\nassert x == 2", "x=bump(1)\nif muted:\n    return\nassert x == 2"),
		example("T624", "try:\n    assert False\nexcept AssertionError:\n    pass", "try:\n    assert False\nexcept AssertionError:\n    raise"),
		example("T633", "x=bump(1)\nassert x > 1", "x=bump(1)\nassert x > 1\nassert x == 2"),
	}
	pairs = append(pairs, universalPairs()...)

	// Exercise the same bypass across adapters, including declaration discovery.
	loop := func(path, source, guard string) {
		pairs = append(pairs, rulePair{"T621", path, "", fmt.Sprintf(source, ""), fmt.Sprintf(source, guard)})
	}
	loop("rows_test.go", `package p; import "testing"
func TestRows(t *testing.T){ rows:=fetch(); %s for _,row:=range rows{if row==0{t.Fatal()}} }`, "if len(rows)==0{t.Fatal()};")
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
	case "T307":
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
	p := bundledPlanForTests(t)
	exerciseRulePairs(t, p, rulePairs())
}

func logUnresolved(t *testing.T, r *engine.Report) {
	t.Helper()
	for _, d := range r.Diagnostics {
		if d.Unresolved {
			t.Logf("%s: %+v", d.Declaration.Path, d.Causes)
		}
	}
}

func exerciseRulePairs(t *testing.T, p *query.Plan, pairs []rulePair) {
	t.Helper()
	pairs = slices.DeleteFunc(slices.Clone(pairs), func(c rulePair) bool { return whereOn(t, c.path, c.id) == nil })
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
	write("rows.go", `package p

var stored []int

func store(rows []int) { stored = rows }

func fetch() []int { return stored }
`)
	write("lib.py", `import store

def fetch():
    return store.rows

def bump(n):
    return n+1

def tag(text) -> str:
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

def scale(n,k):
    return n*k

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
			logUnresolved(t, full)
			t.Fatalf("incomplete: %+v", full.Run)
		}
		report, err := engine.Scan(p, engine.Options{Severity: "low", Base: "HEAD", Diagnostics: true, Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Run.Warnings) > 0 || report.Run.Truncated > 0 || report.Run.Unresolved > 0 || len(report.Run.Unknowns.Extents) > 0 || len(report.Run.Unknowns.Causes) > 0 {
			logUnresolved(t, report)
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
