package main

import (
	"fmt"

	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
	"github.com/paintedwolf-ai/thin/internal/evaluation"
	"github.com/paintedwolf-ai/thin/internal/query"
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
		c.base = pythonCase(base)
		return c
	}
	family := func(id, first, weak, control string) rulePair {
		c := example(id, first, first)
		c.weak += "\ndef test_second():\n    " + weak + "\n"
		c.control += "\ndef test_second():\n    " + control + "\n"
		return c
	}
	const errorsTable = `package p
func TestValidate(t *testing.T) {
 for _,tc:=range []struct{name,input,want string}{
 {name:"left",input:"x",want:"absent"},
 {name:"right",input:"y",want:"invalid"},
 }{t.Run(tc.name,func(t *testing.T){
 err:=validate(tc.input)
 if err==nil||%s{t.Fatal()}
 })}
}`
	pairs := []rulePair{
		family("T647", "assert allowed(2)==True", "assert allowed(3)==True", "assert allowed(0)==False"),
		family("T648", "assert bump(2)>0", "assert bump(3)>0", "assert bump(3)==4"),
		{"T649", "test_ignored.py", "", "from lib import choose\n@pytest.mark.parametrize('a',[2,3])\ndef test_ignored(a):\n    assert choose(1,a)==1\n", "from lib import choose\n@pytest.mark.parametrize('a',[2,3])\ndef test_ignored(a):\n    assert choose(a,1)==a\n"},
		{"T205", "message_test.go", "", `package p
func TestReason(t *testing.T){err:=validate();if err==nil || !strings.Contains(err.Error(),"denied"){t.Fatal()}}`, `package p
func TestReason(t *testing.T){err:=validate();if err==nil || !strings.Contains(err.Error(),"denied"){t.Fatal()};if err!=denied{t.Fatal()}}`},
		{"T650", "lookup.test.ts", "", `test('same',()=>{const a=root.querySelector("a");expect(root.querySelector("a")).toBe(a)})`, `test('same',()=>{const a=root.querySelector("a");expect(a).not.toBeNull();expect(root.querySelector("a")).toBe(a)})`},
		{"T206", "errors_test.go", "", fmt.Sprintf(errorsTable, "!strings.Contains(err.Error(),tc.want)"), fmt.Sprintf(errorsTable, "err.Error()!=tc.want")},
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
		example("T304", "sink.assert_called_once()", "sink.assert_called_once()\nassert status == 3"),
		example("T306", "x=tag('a')\nassert 'bad' not in x", "x=tag('a')\nassert 'bad' not in x\nassert 'a' in x"),
		example("T307", "assert 're' in tag('red')", "assert 'ed!' in tag('red')"),
		family("T308", "assert bump(1) < 3", "assert bump(2) > 1", "assert bump(2) > 2"),
		example("T309", "assert normalize('x') == 'x'", "assert normalize('X') == 'x'"),
		family("T402", "assert bump(1) == 2", "assert bump(1) == 2", "assert bump(2) == 3"),
		family("T403", "assert bump(1) > 0", "assert bump(2) > 0", "assert bump(2) > 2"),
		example("T404", "x=len(items)\nassert x == x", "x=len(items)\nassert x == 2"),
		example("T405", "assert 3 == 3", "assert bump(2) == 3"),
		example("T406", "x=len(items)\ny=x\nassert x == y", "x=len(items)\ny=len(others)\nassert x == y"),
		example("T407", "assert '' in str(data)", "assert 'x' in str(data)"),
		revision("T501", "assert bump(1) == 2", "assert bump(1) > 0", "assert bump(1) == 2"),
		revision("T502", "assert bump(1) == 2", "x=bump(1)", "x=bump(1)\nassert x == 2"),
		revision("T503", "assert bump(1) == 2", "pytest.skip()\nassert bump(1) == 2", "assert bump(1) == 2"),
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
		example("T623", "if muted:\n    return\nassert status", "if False:\n    return\nassert status"),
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
	pairs = append(pairs, alternativePairs()...)
	pairs = append(pairs, observationPairs()...)
	pairs = append(pairs, sequencePairs()...)
	pairs = append(pairs, statePairs()...)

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

func TestContractAuditPairs(t *testing.T) {
	p, err := compile(contractAudit, false)
	if err != nil {
		t.Fatal(err)
	}
	pairs := failurePairs()
	pairs = append(pairs, example("T692", "assert ready()\nrows=fetch()\nfor row in rows:\n    assert row==1", "assert ready()\nrows=fetch()\nassert len(rows)>0\nfor row in rows:\n    assert row==1"))
	exerciseRulePairs(t, p, pairs)
}

const contractAudit = "examples/contract-audit"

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
			// The leading newline keeps identical controls in the changed set.
			write(c.path, "\n"+src)
		}
		git("add", ".")
		report, err := engine.Scan(p, engine.Options{Severity: "low", All: true, Base: "HEAD", Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		if !report.Run.Complete {
			for _, u := range report.Inventory {
				if u.Tier == "unresolved" {
					t.Log(u.Path)
				}
			}
			t.Fatalf("incomplete: %+v", report.Run)
		}
		for _, c := range pairs {
			t.Run(fmt.Sprintf("%s/%s/weak=%v", c.id, c.path, weak), func(t *testing.T) {
				if !slices.ContainsFunc(report.Inventory, func(u evaluation.Unit) bool { return u.Path == c.path }) {
					t.Fatalf("test not analyzed: %s", c.path)
				}
				var hits []string
				found := false
				for _, g := range report.Groups {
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
