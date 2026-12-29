package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestRevisionProofSelection(t *testing.T) {
	files := func(checks ...string) map[string]string {
		goBody := "package p\nimport \"testing\"\nfunc TestAmount(t *testing.T){\nx := amount(3)\n"
		py := "from lib import amount\ndef test_amount():\n    x = amount(3)\n"
		for _, check := range checks {
			goBody += "if !(" + check + ") { t.Fatal() }\n"
			py += "    assert " + check + "\n"
		}
		return map[string]string{
			"lib.go":      "package p\nfunc amount(k int) int { return k+2 }\n",
			"lib_test.go": goBody + "}\n",
			"lib.py":      "def amount(k):\n    return k+2\n",
			"test_lib.py": py,
		}
	}
	for _, tc := range []struct {
		rule, other string
		now         []string
	}{
		{"T501", "x != 7", []string{"x > 0"}},
		{"T651", "x > 0", []string{"x >= 1", "x == x"}},
	} {
		ids := map[string]string{}
		for i, old := range [][]string{{tc.other, "x == 5"}, {"x == 5", tc.other}} {
			t.Run(fmt.Sprintf("%s/%d", tc.rule, i), func(t *testing.T) {
				r := scanRevisions(t, files(old...), files(tc.now...), tc.rule)
				want := map[string]bool{"TestAmount": true, "test_amount": true}
				for _, g := range r.Groups {
					for _, f := range g.Findings {
						if !want[g.Test] || f.Rule.ID != tc.rule || f.ID == "" || f.Witness == nil {
							t.Fatalf("%s unexpected finding %+v", g.Test, f)
						}
						delete(want, g.Test)
						if i > 0 && f.ID != ids[g.Test] {
							t.Errorf("%s changed ID after reorder: %s vs %s", g.Test, f.ID, ids[g.Test])
						}
						ids[g.Test] = f.ID
						if !strings.Contains(f.Evidence, "x == 5") || strings.Contains(f.Evidence, tc.other) {
							t.Errorf("%s wrong prior check in %q", g.Test, f.Evidence)
						}
						if tc.rule == "T651" {
							if !strings.Contains(f.Evidence, "x == x") || strings.Contains(f.Evidence, "x >= 1") {
								t.Errorf("wrong replacement in %q", f.Evidence)
							}
						} else if n, err := strconv.Atoi(f.Witness.Value); !f.Witness.Validated || err != nil || n <= 0 || n == 5 || n == 7 {
							t.Errorf("expected a result rejected only by equality, got %+v", f.Witness)
						}
					}
				}
				if len(want) > 0 {
					t.Errorf("missing %v", want)
				}
			})
		}
	}
}

const removedCheckPolicy = `schema: thinmint.rules/v1
rules:
- id: LOST
  title: Removed check
  scope: change
  severity: high
  claim: cannot_fail
  gate: true
  select:
    from: change.pairs
    as: pair
    where:
      all:
      - complete: before
      - complete: after
      - exists:
          from: change.removed
          as: prior
          where: {fact: [same, prior, prior]}
  witness: revision_pair
  risk: This check no longer runs.
  advice: Verify the omitted behavior.
`

func TestRevisionAcknowledgement(t *testing.T) {
	t.Parallel()
	const header = "from lib import tag, grade\n\ndef test_record():\n"
	const keep = "    assert tag(2) == 4\n"
	const a = "    assert tag(3) == 5\n"
	const b = "    assert grade(4) == 8\n"
	const path = "test_record.py"
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		path:          header + keep + a + b,
		"lib.py":      "def tag(k):\n    return k + 2\ndef grade(x):\n    return 2*x\n",
		"policy.yaml": removedCheckPolicy,
	})
	scan := func(current string, useAck bool, wantExit int) string {
		t.Helper()
		writeGateFiles(t, dir, map[string]string{path: header + current})
		args := []string{"scan", "--changed", "HEAD", "--format", "json", "--gate", "--rules-file", "policy.yaml"}
		if useAck {
			args = append(args, "--acknowledged", "ack.yaml")
		}
		code, out, err := runBinary(t, bin, dir, args...)
		if code != wantExit {
			t.Fatalf("exit %d: %s", code, err)
		}
		r := decodeGateReport(t, out)
		ids := findingIDs(&r, "LOST")
		if code == 0 && len(ids) == 0 && len(r.Acknowledged) == 1 {
			return r.Acknowledged[0].ID
		}
		if code != 1 || len(ids) != 1 || ids[0] == "" || len(r.Acknowledged) != 0 {
			t.Fatalf("exit %d findings %v acknowledged %v", code, ids, r.Acknowledged)
		}
		return ids[0]
	}
	first := scan(keep+b, false, 1)
	writeGateFiles(t, dir, map[string]string{"ack.yaml": fmt.Sprintf("schema: thinmint.ack/v1\nacknowledged:\n  - id: %s\n    reason: tag covered independently\n", first)})
	if got := scan(b+keep, true, 0); got != first {
		t.Fatalf("retained checks reordered: %s vs %s", first, got)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "remove tag check")
	removeB := scan(keep, true, 1)
	if removeB == first {
		t.Fatal("tag acknowledgement suppressed grade deletion")
	}
	swap := scan(keep+a, false, 1)
	runGit(t, dir, "commit", "-qam", "replace grade with tag")
	if got := scan(keep+b, false, 1); got == swap {
		t.Fatal("opposite edits shared one ID")
	}
	if got := scan(keep, false, 1); got != first {
		t.Fatal("unchanged grade check affected removal ID")
	}
	writeGateFiles(t, dir, map[string]string{path: header + keep + b + b})
	runGit(t, dir, "commit", "-qam", "check grade twice")
	if got := scan(keep, false, 1); got == removeB {
		t.Fatal("one and two removals shared one ID")
	}
}

// The spelling of the property is identical, but the receiver changes at
// each assignment. An alias for a retained receiver leaves its check intact.
func TestRevisionProjectionIdentity(t *testing.T) {
	for _, check := range []struct{ name, goCheck, pyCheck string }{
		{"field", ".Status != 200", ".status == 200"},
		{"expression", ".Status / 100 != 2", ".status // 100 == 2"},
		{"index", `["status"] != 200`, `["status"] == 200`},
	} {
		t.Run(check.name, func(t *testing.T) { checkProjection(t, check.goCheck, check.pyCheck, check.name == "index") })
	}
}

func checkProjection(t *testing.T, goCheck, pyCheck string, index bool) {
	goLib := "package lib\ntype Response struct{ Status int }\nfunc fetch(i int) Response {return Response{Status:200}}\n"
	pyLib := "class Response:\n    status = 200\ndef fetch(i):\n    return Response()\n"
	if index {
		goLib = "package lib\nfunc fetch(i int) map[string]int {return map[string]int{\"status\":200}}\n"
		pyLib = "def fetch(i): return {'status':200}\n"
	}
	files := func(first int, alias bool) map[string]string {
		g := "package lib\nimport \"testing\"\nfunc TestStatus(t *testing.T){\n"
		p := "from lib import fetch\ndef test_status():\n"
		for i := 1; i <= 3; i++ {
			assign := "="
			if i == 1 {
				assign = ":="
			}
			g += fmt.Sprintf("r %s fetch(%d)\n", assign, i)
			p += fmt.Sprintf("    r = fetch(%d)\n", i)
			if i < first {
				continue
			}
			receiver := "r"
			if alias && i == 3 {
				g += "a := r\n"
				p += "    a = r\n"
				receiver = "a"
			}
			g += "if " + receiver + goCheck + " { t.Fatal() }\n"
			p += "    assert " + receiver + pyCheck + "\n"
		}
		return map[string]string{
			"lib.go":      goLib,
			"lib.py":      pyLib,
			"lib_test.go": g + "}\n",
			"test_lib.py": p,
			"policy.yaml": removedCheckPolicy,
		}
	}
	dir := initGitFixture(t, files(1, false))
	scan := binaryScanner(t, buildThinmintBinary(t))
	var ack strings.Builder
	ack.WriteString("schema: thinmint.ack/v1\nacknowledged:\n")
	for i := 2; i <= 3; i++ {
		writeGateFiles(t, dir, files(i, true))
		args := []string{"--rules-file", "policy.yaml", "--changed", "HEAD"}
		if i == 3 {
			args = append(args, "--acknowledged", "ack.yaml")
		}
		r := scan(dir, args...)
		if len(r.Acknowledged) != 0 || len(findingIDs(&r, "LOST")) != 2 {
			t.Fatalf("step %d: groups=%v acknowledged=%v", i, r.Groups, r.Acknowledged)
		}
		for _, group := range r.Groups {
			for _, f := range group.Findings {
				line := group.Declaration.Line + i
				found := false
				for _, site := range f.Related {
					if site.Line == line && site.Path == group.Declaration.Path {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: expected removed assertion on base line %d, got %v", group.Test, line, f.Related)
				}
				fmt.Fprintf(&ack, "  - id: %s\n    reason: first result checked elsewhere\n", f.ID)
			}
		}
		if i == 2 {
			writeGateFiles(t, dir, map[string]string{"ack.yaml": ack.String()})
			runGit(t, dir, "add", ".")
			runGit(t, dir, "commit", "-qm", "check only later responses")
		}
	}
}

func TestRevisionBypassIdentity(t *testing.T) {
	t.Parallel()
	files := func(flag string) map[string]string {
		g, p := "", ""
		if flag != "" {
			g = "if " + flag + " { return }\n"
			p = "    if flags." + flag + ": return\n"
		}
		return map[string]string{
			"lib.go":      "package lib\nvar quiet,optimize bool\nfunc score(n int) int {return n+1}\n",
			"lib_test.go": "package lib\nimport \"testing\"\nfunc TestResult(t *testing.T){\n" + g + "if score(1)!=2 { t.Fatal() }\n}\n",
			"lib.py":      "def score(n): return n+1\n",
			"test_lib.py": "from lib import score\nfrom sys import flags\ndef test_result():\n" + p + "    assert score(1)==2\n",
		}
	}
	dir := initGitFixture(t, files(""))
	scan := binaryScanner(t, buildThinmintBinary(t))
	seen := map[string]bool{}
	for _, flag := range []string{"quiet", "optimize"} {
		writeGateFiles(t, dir, files(flag))
		r := scan(dir, "--changed", "HEAD", "--rule", "T652")
		ids := findingIDs(&r, "T652")
		if len(ids) != 2 {
			t.Fatalf("%s: bypass ids %v", flag, ids)
		}
		for _, id := range ids {
			if id == "" || seen[id] {
				t.Errorf("%s: repeated bypass id %q", flag, id)
			}
			seen[id] = true
		}
	}
}

func TestRevisionLoopBypassIdentity(t *testing.T) {
	t.Parallel()
	files := func(prefix, iter string) map[string]string {
		body := "    assert score(1) == 2\n"
		if iter != "" {
			body = prefix + "    for item in " + iter + ":\n        assert score(1) == 2\n"
		}
		return map[string]string{
			"lib.py":      "import sys\ndef score(n): return n + 1\ndef items(): return sys.argv[1:]\ndef others(): return sys.argv[2:]\n",
			"test_lib.py": "from lib import score, items, others\ndef test_result():\n" + body,
		}
	}
	dir := initGitFixture(t, files("", ""))
	scan := binaryScanner(t, buildThinmintBinary(t))
	scanID := func(prefix, iter string) string {
		t.Helper()
		writeGateFiles(t, dir, files(prefix, iter))
		r := scan(dir, "--changed", "HEAD", "--rule", "T652")
		ids := findingIDs(&r, "T652")
		if len(ids) != 1 || ids[0] == "" {
			t.Fatalf("%s: loop bypass ids %v", iter, ids)
		}
		return ids[0]
	}
	itemsID := scanID("", "items()")
	movedItemsID := scanID("\n\n", "items()")
	if movedItemsID != itemsID {
		t.Errorf("moving lines above loop changed bypass id: %q vs %q", movedItemsID, itemsID)
	}
	othersID := scanID("", "others()")
	if othersID == itemsID {
		t.Errorf("different loop sources shared bypass id %q", othersID)
	}
}

func TestRevisionPathKeyAndModeledInputs(t *testing.T) {
	t.Parallel()
	const libSrc = "import sys\ndef score(n): return n + 1\ndef items(arg=''): return sys.argv[1:]\n"
	const baseTest = "from lib import score, items\ndef test_result():\n    assert score(1) == 2\n"
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"lib.py":      libSrc,
		"test_lib.py": baseTest,
	})
	scanWithAck := func(testSrc, ackID string, wantAck bool) string {
		t.Helper()
		writeGateFiles(t, dir, map[string]string{"test_lib.py": testSrc})
		args := []string{"scan", "--changed", "HEAD", "--format", "json", "--rule", "T652"}
		if ackID != "" {
			writeGateFiles(t, dir, map[string]string{
				"ack.yaml": fmt.Sprintf("schema: thinmint.ack/v1\nacknowledged:\n  - id: %s\n    reason: covered elsewhere\n", ackID),
			})
			args = append(args, "--acknowledged", "ack.yaml")
		}
		code, out, err := runBinary(t, bin, dir, args...)
		if code != 0 {
			t.Fatalf("exit %d (want 0): %s\n%s", code, err, out)
		}
		r := decodeGateReport(t, out)
		ids := findingIDs(&r, "T652")
		if wantAck {
			if len(ids) != 0 || len(r.Acknowledged) != 1 {
				t.Fatalf("expected 1 acknowledged finding, got ids=%v ack=%v", ids, r.Acknowledged)
			}
			return r.Acknowledged[0].ID
		}
		if len(ids) != 1 || ids[0] == "" || len(r.Acknowledged) != 0 {
			t.Fatalf("expected 1 active finding, got ids=%v ack=%v", ids, r.Acknowledged)
		}
		return ids[0]
	}
	loopBody := func(setup, iter string) string {
		return "from lib import score, items\ndef test_result():\n" + setup + "    for item in " + iter + ":\n        assert score(1) == 2\n"
	}

	// 1. Whitespace inside strings changes the ID and does not carry over acknowledgement.
	oneSpace := scanWithAck(loopBody("", `items("a b")`), "", false)
	twoSpaces := scanWithAck(loopBody("", `items("a  b")`), oneSpace, false)
	if twoSpaces == oneSpace {
		t.Fatalf(`items("a b") and items("a  b") shared bypass ID %q`, oneSpace)
	}

	// 2. Layout outside strings keeps the same ID and carries over acknowledgement.
	noSpace := scanWithAck(loopBody("", `items()`), "", false)
	withSpace := scanWithAck(loopBody("", `items( )`), noSpace, true)
	if withSpace != noSpace {
		t.Fatalf(`items() and items( ) got different IDs: %q vs %q`, noSpace, withSpace)
	}

	// 3. A changed value behind the same argument name gets a new ID and breaks acknowledgement.
	argA := scanWithAck(loopBody("    arg = \"a\"\n", `items(arg)`), "", false)
	argB := scanWithAck(loopBody("    arg = \"b\"\n", `items(arg)`), argA, false)
	if argB == argA {
		t.Fatalf("changed value behind same argument name shared ID %q", argA)
	}

	// 4. An unknown input stays unknown and does not collide with a known value.
	unknownSrc := "from ext import arg\nfrom lib import score, items\ndef test_result():\n    for item in items(arg):\n        assert score(1) == 2\n"
	argUnknown := scanWithAck(unknownSrc, argA, false)
	if argUnknown == argA || argUnknown == argB {
		t.Fatalf("unknown input collided with known value ID: unknown=%q a=%q b=%q", argUnknown, argA, argB)
	}

	// 5. Plain branch guard: changed value behind same argument name gets a new
	// ID and breaks acknowledgement, while layout whitespace preserves it.
	branchBody := func(setup, cond string) string {
		return "from lib import score, items\ndef test_result():\n" + setup + "    if " + cond + ":\n        return\n    assert score(1) == 2\n"
	}
	guardA := scanWithAck(branchBody("    arg = \"a\"\n", `items(arg)`), "", false)
	guardB := scanWithAck(branchBody("    arg = \"b\"\n", `items(arg)`), guardA, false)
	if guardB == guardA {
		t.Fatalf("changed value behind branch guard argument shared ID %q", guardA)
	}
	guardCompact := scanWithAck(branchBody("", `items()`), "", false)
	guardSpaced := scanWithAck(branchBody("", `items( )`), guardCompact, true)
	if guardSpaced != guardCompact {
		t.Fatalf("branch guard items() and items( ) got different IDs: %q vs %q", guardCompact, guardSpaced)
	}
}

func TestRevisionCompleteLoss(t *testing.T) {
	files := func(edited bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "import pytest\nfrom lib import one\n"
		for _, name := range []string{"Sum", "Double", "Skipped", "Kept"} {
			g += "func Test" + name + "(t *testing.T){\n"
			p += "def test_" + name + "():\n"
			if edited && name == "Skipped" {
				g += "t.Skip()\n"
				p += "    pytest.skip()\n"
			}
			g += "x := one()\n"
			p += "    x = one()\n"
			want := "8192"
			if name == "Sum" {
				want = "18"
				g += strings.Repeat("x = x + one()\n", 17)
				p += strings.Repeat("    x = x + one()\n", 17)
			} else {
				g += strings.Repeat("x = x + x\n", 13)
				p += strings.Repeat("    x = x + x\n", 13)
			}
			if edited && (name == "Sum" || name == "Double") {
				g += "_ = x\n"
			} else {
				g += "if x != " + want + " { t.Fatal() }\n"
				p += "    assert x == " + want + "\n"
			}
			g += "}\n"
		}
		return map[string]string{"lib.go": "package p\nfunc one() int {return 1}\n", "lib.py": "def one(): return 1\n", "lib_test.go": g, "test_lib.py": p}
	}
	r := scanRevisions(t, files(false), files(true), "T502", "T503")
	want := map[string]string{"TestSum": "T502", "TestDouble": "T502", "TestSkipped": "T503", "test_Sum": "T502", "test_Double": "T502", "test_Skipped": "T503"}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if want[g.Test] != f.Rule.ID {
				t.Errorf("unexpected %s on %s", f.Rule.ID, g.Test)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}

func TestRemovalAfterProviderHandoff(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, tc := range []struct {
		name, handoff string
		exit          int
	}{
		{"alternate", "    if flag:\n        yield 1\n        return\n    yield 2", 1},
		{"missing", "    if stop:\n        return\n    if flag:\n        yield 1\n        return\n    yield 2", 0},
		{"repeated", "    yield 1\n    yield 2", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := `import pytest
from vendor import flag, stop
from lib import bump

@pytest.fixture(autouse=True)
def prepare():
` + tc.handoff + `

def test_result():
    assert bump(1) == 2
`
			dir := initGitFixture(t, map[string]string{
				"lib.py":         "def bump(n): return n + 1\n",
				"test_result.py": source + "    assert bump(2) == 3\n",
				"policy.yaml":    removedCheckPolicy,
			})
			writeGateFiles(t, dir, map[string]string{"test_result.py": source})
			exit, out, err := runBinary(t, bin, dir, "scan", "--changed", "HEAD", "--gate", "--rules-file", "policy.yaml", "--format", "json")
			r := decodeGateReport(t, out)
			if exit != tc.exit || len(findingIDs(&r, "LOST")) != tc.exit || r.Run.Unresolved != 1-tc.exit {
				t.Fatalf("gate %d (%s): %+v", exit, err, r)
			}
		})
	}
}
