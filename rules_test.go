package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// Each pair changes the premise of one rule. Other rules are free to match
// either side, including at assertion scope inside an otherwise strong test.
type rulePair struct {
	id, path, base, weak, control string
}

func pythonCase(body string) string {
	return "from lib import bump, tag, allowed, choose, fetch\n\ndef test_case():\n    " + strings.ReplaceAll(body, "\n", "\n    ") + "\n"
}
func example(id, weak, control string) rulePair {
	return rulePair{id, "test_" + id + ".py", "", pythonCase(weak), pythonCase(control)}
}

func universalPairs() []rulePair {
	var pairs []rulePair
	add := func(path, body, guard string) {
		pairs = append(pairs, rulePair{"T625", path, "", fmt.Sprintf(body, ""), fmt.Sprintf(body, guard)})
	}
	add("test_every.py", "from lib import fetch\ndef test_every():\n    rows=fetch()\n    %sassert all(row > 0 for row in rows)\n", "assert len(rows)>0\n    ")
	add("every_test.go", `package p
import (
	"slices"
	"testing"
)
func TestEvery(t *testing.T){ rows:=fetch(); %s if slices.ContainsFunc(rows, func(row int) bool {return row<1}) { t.Fatal() } }`, "if len(rows)==0 {t.Fatal()};")
	return append(pairs,
		rulePair{"T625", "test_negative_any.py", "", "from lib import fetch\ndef test_rows():\n    assert not any(row < 1 for row in fetch())\n", "from lib import fetch\ndef test_rows():\n    assert any(row < 1 for row in fetch())\n"},
		rulePair{"T625", "test_range.py", "", "def test_range():\n    assert all(x for x in range(1,1))\n", "def test_range():\n    assert all(x for x in range(1,2))\n"},
	)
}

func rulePairs() []rulePair {
	revision := func(id, base, weak, control string) rulePair {
		c := example(id, weak, control)
		// Keep semantically identical revision controls in the direct edit set.
		c.base = pythonCase("_ = 0\n" + base)
		return c
	}
	pairs := []rulePair{
		example("T606", "x=3\nassert bump(x) == x+1", "x=3\nassert bump(x) == 4"),
		example("T614", "a=1\nx=bump(a)\nassert a==1", "a=1\nx=bump(a)\nassert x==2"),
		example("T306", "x=tag('a')\nassert 'bad' not in x", "x=tag('a')\nassert 'bad' not in x\nassert 'a' in x"),
		example("T307", "assert 're' in tag('red')", "assert 'ed!' in tag('red')"),
		{"T307", "test_whole_input.py", "", pythonCase("assert 'red' in tag('red')"), pythonCase("assert 'red!' in tag('red')")},
		{"T307", "test_other_check.py", "", pythonCase("assert bump(1) == 2\nassert 'red' in tag('red')"), pythonCase("assert bump(1) == 2\nassert 'red!' in tag('red')")},
		{"T307", "test_edge.py", "", pythonCase("assert tag('red').startswith('red')"), pythonCase("assert tag('red').endswith('red!')")},
		example("T404", "x=len(items)\nassert x == x", "x=len(items)\nassert x == 2"),
		example("T405", "assert 3 == 3", "assert bump(2) == 3"),
		revision("T501", "assert bump(1) == 2", "assert bump(1) > 0", "assert bump(1) == 2"),
		revision("T502", "assert bump(1) == 2", "x=bump(1)", "x=bump(1)\nassert x == 2"),
		{"T503", "test_T503.py", "import pytest\n" + pythonCase("_ = 0\nassert bump(1) == 2"), "import pytest\n" + pythonCase("pytest.skip()\nassert bump(1) == 2"), "import pytest\n" + pythonCase("assert bump(1) == 2")},
		revision("T504", "assert bump(1) == 2\nassert bump(2) == 3", "assert bump(1) == 2", "assert bump(1) == 2\nassert bump(3) == 4"),
		revision("T651", "x=bump(1)\nassert x == 2", "x=bump(1)\nassert x == x", "x=bump(1)\nassert x == 2"),
		revision("T652", "assert bump(1) == 2", "if muted:\n    return\nassert bump(1) == 2", "if False:\n    return\nassert bump(1) == 2"),
		example("T605", "assert bump(1) == bump(1)", "assert bump(1) == 2"),
		example("T612", "x=bump(1)\nx=2\nassert x == 2", "x=bump(1)\nassert x == 2\nx=2"),
		{"T621", "test_T621.py", "", "from lib import fetch\n" + pythonCase("rows = fetch()\nfor item in rows:\n    assert item"), "from lib import fetch\n" + pythonCase("rows = fetch()\nassert rows\nfor item in rows:\n    assert item")},
		example("T622", "x=bump(1)\nif x:\n    assert x == 2", "x=bump(1)\nif x:\n    assert x == 2\nelse:\n    assert x == 0"),
		example("T623", "x=bump(1)\nif x == 0:\n    return\nassert x == 2", "x=bump(1)\nif muted:\n    return\nassert x == 2"),
		example("T624", "try:\n    assert False\nexcept AssertionError:\n    pass", "try:\n    assert False\nexcept AssertionError:\n    raise"),
	}
	pairs = append(pairs, universalPairs()...)

	// Exercise the same bypass across supported adapters, including declaration discovery.
	loop := func(path, source, guard string) {
		pairs = append(pairs, rulePair{"T621", path, "", fmt.Sprintf(source, ""), fmt.Sprintf(source, guard)})
	}
	loop("rows_test.go", `package p
import "testing"
func TestRows(t *testing.T){ rows:=fetch(); %s for _,row:=range rows{if row!="a"{t.Fatal()}} }`, "if len(rows)==0{t.Fatal()};")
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
	case "T501":
		n, err := strconv.Atoi(x)
		if err != nil || f.Witness.Type != "number" {
			t.Fatalf("invalid numeric witness: %+v", f.Witness)
		}
		if n <= 0 || n == 2 {
			t.Errorf("witness fails replay: %d", n)
		}
	}
}

func TestBuiltins(t *testing.T) {
	p := bundledPlanForTests(t)
	t.Log(len(p.Rules), len(p.Predicates), p.Digest)
}

func TestBuiltinRulePairs(t *testing.T) {
	p := bundledPlanForTests(t)
	exerciseRulePairs(t, p, rulePairs())
}

func exerciseRulePairs(t *testing.T, p *query.Plan, pairs []rulePair) {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	// Hooks may export GIT_DIR and GIT_INDEX_FILE pointing outside this fixture.
	testgit.IsolateProcess(t)
	git := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
	}
	write := func(path, src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "--template=")
	write("go.mod", "module example.test/pairs\n")
	write("prod.go", `package p
import "os"
func fetch() []string { return os.Args[1:] }
`)
	write("lib.py", `import sys

def fetch():
    return sys.argv[1:]

def bump(n):
    return n+1

def tag(text: str) -> str:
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

func copyEarlyReturnBundle(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"helper.json", "rule.yaml"} {
		src, err := os.ReadFile(filepath.Join("examples", "early-return", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), src, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIRuntimeValidateLiteralDashHelpAndErrorOrdering(t *testing.T) {
	t.Run("rules validate --help validates a real disposable directory and rejects missing literal --help", func(t *testing.T) {
		validRoot := t.TempDir()
		copyEarlyReturnBundle(t, filepath.Join(validRoot, "--help"))
		t.Chdir(validRoot)
		var out bytes.Buffer
		if err := runTo([]string{"rules", "validate", "--help"}, &out); err != nil {
			t.Fatalf("runTo(rules validate --help) on valid bundle = %v, want nil (exit code %d)", err, exitCode(err))
		}
		// Extra tail after literal --help still fails with usage (exit 2).
		err := runTo([]string{"rules", "validate", "--help", "extra"}, &out)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(rules validate --help extra) = %v (exit %d), want usage (exit 2)", err, exitCode(err))
		}

		// Contrast: when no --help bundle exists, rules validate --help must fail
		// as a bundle validation error (not succeed as help output).
		emptyRoot := t.TempDir()
		t.Chdir(emptyRoot)
		err = runTo([]string{"rules", "validate", "--help"}, &out)
		if err == nil || errors.Is(err, usage) || exitCode(err) == 0 {
			t.Fatalf("runTo(rules validate --help) with missing directory = %v (exit %d), want non-usage validation error", err, exitCode(err))
		}
	})

	t.Run("rules schema --help fails with usage while rules reference --help succeeds", func(t *testing.T) {
		var out bytes.Buffer
		err := runTo([]string{"rules", "schema", "--help"}, &out)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(rules schema --help) = %v (exit %d), want usage (exit 2)", err, exitCode(err))
		}
		if err := runTo([]string{"rules", "reference", "--help"}, &out); err != nil {
			t.Fatalf("runTo(rules reference --help) = %v, want nil", err)
		}
	})

	t.Run("frameworks.Extended error precedes Stage-2 extra-argument usage error", func(t *testing.T) {
		var out bytes.Buffer
		missing := filepath.Join(t.TempDir(), "missing-frameworks.yaml")
		err := runTo([]string{"frameworks", "--frameworks-file", missing, "extra"}, &out)
		if err == nil || errors.Is(err, usage) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("runTo(frameworks --frameworks-file missing extra) = %v, want frameworks.Extended os.ErrNotExist before usage", err)
		}
	})

	t.Run("non-rules commands with validate token and valid bundle never enter rules validate branch", func(t *testing.T) {
		testgit.IsolateProcess(t)
		dir := t.TempDir()
		bundleDir := filepath.Join(dir, "bundle")
		copyEarlyReturnBundle(t, bundleDir)

		// predicates validate <bundle> must fail with usage (exit 2).
		var predOut bytes.Buffer
		err := runTo([]string{"predicates", "validate", bundleDir}, &predOut)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(predicates validate %s) = %v (exit %d), want usage (exit 2)", bundleDir, err, exitCode(err))
		}

		// explain validate <bundle> must fail with a non-zero exit (not validate the bundle).
		var expOut bytes.Buffer
		err = runTo([]string{"explain", "validate", bundleDir}, &expOut)
		if err == nil || exitCode(err) == 0 {
			t.Fatalf("runTo(explain validate %s) = %v (exit %d), want non-zero failure", bundleDir, err, exitCode(err))
		}

		// scan with a real target directory literally named "validate" containing a test
		// that triggers the custom rule from --rules-file must scan rather than entering
		// rules validate or hitting a validation-path conflict.
		validateTarget := filepath.Join(dir, "validate")
		if err := os.MkdirAll(validateTarget, 0o700); err != nil {
			t.Fatal(err)
		}
		sampleTest := `import sys
def test_items():
    rows = sys.argv[1:]
    if len(rows) == 0:
        return
    for item in rows:
        assert item == "wolf"
`
		if err := os.WriteFile(filepath.Join(validateTarget, "test_items.py"), []byte(sampleTest), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "init")
		testgit.Run(t, dir, "add", "validate/test_items.py")
		t.Chdir(dir)
		var scanOut bytes.Buffer
		err = runTo([]string{"scan", "--format", "json", "--rules-file", bundleDir, "validate", bundleDir}, &scanOut)
		if err != nil && exitCode(err) != 1 {
			t.Fatalf("runTo(scan --rules-file bundle validate bundle) = %v (exit %d), want scan completion (exit 0 or 1)", err, exitCode(err))
		}
		var rep engine.Report
		if err := json.Unmarshal(scanOut.Bytes(), &rep); err != nil {
			t.Fatalf("decode scan JSON report: %v (output=%q)", err, scanOut.String())
		}
		if rep.Run.Files != 1 || rep.Run.Tests != 1 {
			t.Fatalf("scan report Files=%d Tests=%d, want 1 and 1", rep.Run.Files, rep.Run.Tests)
		}
		if len(rep.Groups) != 1 || rep.Groups[0].Test != "test_items" || len(rep.Groups[0].Findings) != 1 || rep.Groups[0].Findings[0].Rule.ID != "Study01" {
			t.Fatalf("unexpected scan findings for custom rule bundle: %+v", rep.Groups)
		}
	})
}
