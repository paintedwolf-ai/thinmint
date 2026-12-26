package main

import (
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A case that passes the new comparison still has to reach the end of the test.
func TestChangedResultConsumers(t *testing.T) {
	base, current := map[string]string{}, map[string]string{}
	type change struct{ kind, consumer string }
	want := map[string]change{}
	for kind, old := range map[string]string{"Exact": "== 2", "Bound": "> 0"} {
		for name, reader := range map[string]string{
			"Divisor": "4 / x", "Remainder": "4 % x", "Later": "4 / x", "Numerator": "x / 2", "Separate": "4 / score(3)",
		} {
			id := kind + name
			dir := strings.ToLower(id) + "/"
			want["Test"+id], want["test_"+strings.ToLower(id)] = change{kind, name}, change{kind, name}
			for cond, files := range map[string]map[string]string{old: base, ">= 0": current} {
				pre, post := "    _ = "+reader+"\n", ""
				if name == "Later" {
					pre, post = post, pre
				}
				files[dir+"prod.go"] = "package score\nfunc score(n int) int { return n+1 }\n"
				files[dir+"prod_test.go"] = "package score\nimport \"testing\"\nfunc Test" + id + "(t *testing.T) {\n    x := score(1)\n" + pre + "    if !(x " + cond + ") { t.Fatal() }\n" + post + "}\n"
				files[dir+"__init__.py"] = ""
				files[dir+"prod.py"] = "def score(n):\n    return n+1\n"
				files[dir+"test_score.py"] = "from .prod import score\ndef test_" + strings.ToLower(id) + "():\n    x = score(1)\n" + pre + "    assert x " + cond + "\n" + post
			}
		}
	}
	r := scanRevisionExact(t, base, current, engine.Options{Base: "HEAD", Severity: "low"})
	if r.Run.Tests != len(want) || r.Run.Checks != len(want) || r.Run.Unresolved != 0 {
		t.Fatalf("tests=%d checks=%d unresolved=%d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T501" {
				continue
			}
			tc, ok := want[g.Test]
			if !ok || f.Witness == nil || !f.Witness.Validated {
				t.Fatalf("%s: unexpected change %+v", g.Test, f)
			}
			n, err := strconv.Atoi(f.Witness.Value)
			divisor := tc.consumer != "Numerator" && tc.consumer != "Separate"
			if err != nil || n < 0 || divisor && n == 0 || tc.kind == "Exact" && n == 2 || tc.kind == "Bound" && n != 0 {
				t.Errorf("%s: invalid result %q", g.Test, f.Witness.Value)
			}
			delete(want, g.Test)
		}
	}
	for name, tc := range want {
		if tc.kind == "Exact" || tc.consumer == "Numerator" || tc.consumer == "Separate" {
			t.Errorf("%s: missing %s", name, tc.kind)
		}
	}
}

// The old answer is "a". Keeping its length permits other strings, but a
// later calculation can still depend on the first character.
func TestChangedTextConsumers(t *testing.T) {
	base, current := map[string]string{}, map[string]string{}
	guarded := map[string]bool{}
	for _, tc := range []struct{ name, goUse, pyUse string }{
		{"Index", "value[0]", "value[0]"},
		{"Guard", "1 / (value[0] - 120)", "1 / (value[0] == 'a')"},
		{"Separate", "1 / (5 - 3)", "1 / (5 - 3)"},
	} {
		dir := strings.ToLower(tc.name) + "/"
		goName, pyName := "Test"+tc.name, "test_"+strings.ToLower(tc.name)
		guarded[goName], guarded[pyName] = tc.name == "Guard", tc.name == "Guard"
		for changed, files := range map[bool]map[string]string{false: base, true: current} {
			goCheck, pyCheck := "value != \"a\"", "value == 'a'"
			if changed {
				goCheck, pyCheck = "len(value) != 1", "len(value) == 1"
			}
			files[dir+"prod.go"] = "package demo\nfunc label(n int) string { return \"a\" }\n"
			files[dir+"label_test.go"] = "package demo\nimport \"testing\"\nfunc " + goName + "(t *testing.T){\n    value := label(1)\n    _ = " + tc.goUse + "\n    if " + goCheck + " {t.Fatal()}\n}\n"
			files[dir+"__init__.py"] = ""
			files[dir+"prod.py"] = "def label(n):\n    return 'a'\n"
			files[dir+"test_label.py"] = "from .prod import label\ndef " + pyName + "():\n    value = label(1)\n    _ = " + tc.pyUse + "\n    assert " + pyCheck + "\n"
		}
	}
	r := scanRevisionExact(t, base, current, engine.Options{Base: "HEAD", Severity: "low"})
	if r.Run.Tests != len(guarded) || r.Run.Checks != len(guarded) || r.Run.Unresolved != 0 {
		t.Fatalf("tests=%d checks=%d unresolved=%d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T654" {
				continue
			}
			guard, ok := guarded[g.Test]
			if !ok || f.Witness == nil || !f.Witness.Validated {
				t.Fatalf("%s: missing result evidence", g.Test)
			}
			s, err := strconv.Unquote(f.Witness.Value)
			if err != nil || len(s) != 1 || s == "a" || guard && (s == "x" || g.Test == "test_guard") {
				t.Errorf("%s: unsafe alternative %q", g.Test, f.Witness.Value)
			}
			delete(guarded, g.Test)
		}
	}
	for name, guard := range guarded {
		if !guard {
			t.Errorf("%s: missed safe text change", name)
		}
	}
}

// Removing a check on a different result stands on its own. Dropping the
// exact comparison on a retained result can instead admit a concrete value.
func TestDeletedComparison(t *testing.T) {
	base, after := map[string]string{}, map[string]string{}
	for i, files := range []map[string]string{base, after} {
		files["amount.go"] = "package p\nfunc amount(n int) int { return n+1 }\nfunc price(n int) int { return n+1 }\n"
		files["amount.py"] = "def amount(n):\n    return n+1\ndef price(n):\n    return n+1\n"
		files["amount_test.go"] = "package p\nimport \"testing\"\nfunc TestSeparate(t *testing.T){\nw:=2\n" +
			[]string{"if amount(1)!=w{t.Fatal()}\n", ""}[i] + "if price(1)!=w{t.Fatal()}\n}\n" +
			"func TestAlias(t *testing.T){\nx:=amount(1)\n" +
			[]string{"a:=x\nif 2!=a{t.Fatal()}\n", ""}[i] + "if x<=0{t.Fatal()}\n}\n"
		files["test_amount.py"] = "from amount import amount, price\ndef test_separate():\n    w = 2\n" +
			[]string{"    assert amount(1) == w\n", ""}[i] + "    assert price(1) == w\n" +
			"def test_alias():\n    x = amount(1)\n" +
			[]string{"    a = x\n    assert 2 == a\n", ""}[i] + "    assert x > 0\n"
	}
	r := scanRevisions(t, base, after, "T501", "T504")
	want := map[string]string{"TestSeparate": "T504", "test_separate": "T504", "TestAlias": "T501", "test_alias": "T501"}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != want[g.Test] || f.Witness == nil {
				t.Fatalf("unexpected %s for %s with witness %+v", f.Rule.ID, g.Test, f.Witness)
			}
			if f.Rule.ID == "T501" {
				n, err := strconv.Atoi(f.Witness.Value)
				if !f.Witness.Validated || err != nil || n <= 0 || n == 2 {
					t.Errorf("%s: invalid replacement %+v", g.Test, f.Witness)
				}
			}
			delete(want, g.Test)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v", want)
	}
}

func TestRemovedOperandSource(t *testing.T) {
	files := func(deletedGo, deletedPy string) map[string]string {
		return map[string]string{
			"packet.go": `package packet
func fill(buf []int) int { buf[1] = 9; return len(buf) }
func first(buf []int) int { return buf[0] }
`,
			"packet_test.go": `package packet
import "testing"
func TestPacket(t *testing.T) {
    buf := []int{1, 2}
    n := fill(buf)
` + deletedGo + `    if n != 2 { t.Fatal() }
}
`,
			"packet.py": `def fill(buf):
    buf[1] = 9
    return len(buf)
def first(buf): return buf[0]
def tag(): return b"ok"
`,
			"test_packet.py": `from packet import fill, first, tag
def test_packet():
    buf = [1, 2]
    n = fill(buf)
    value = tag()
` + deletedPy + `    assert n == 2
    assert value == b"ok"
`,
		}
	}
	const goCheck = "    if buf[0] != 1 { t.Fatal() }\n"
	const pyChecks = "    assert value != b'bad'\n    assert buf[0] == 1\n"
	after := files("", "")
	// A possible write through buf does not establish that the first element changed.
	r := scanRevisions(t, files(goCheck, pyChecks), after, "T504")
	if r.Run.Tests != 2 || r.Run.Truncated != 0 || hasRule(r, "T504") {
		t.Fatalf("unexpected loss on retained results: %+v", r.Groups)
	}

	before := files(goCheck+"    if first(buf) != 1 { t.Fatal() }\n", pyChecks+"    assert first(buf) == 1\n")
	r = scanRevisions(t, before, after, "T504")
	want := map[string]int{"packet_test.go": 7, "test_packet.py": 8}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			file := g.Declaration.Path
			line, ok := want[file]
			if !ok || !hasRelatedSpan(&f, file, line) || f.Witness == nil || f.Witness.Type != "revision_pair" || f.Witness.Validated {
				t.Errorf("%s: expected the dropped call and its check, got %+v", file, f)
			}
			delete(want, file)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing removed calls in %v", want)
	}
}

func TestRemovedEnumComparison(t *testing.T) {
	files := func(extra string) map[string]string {
		return map[string]string{
			"doors.py": `from enum import Enum
class Position(Enum):
    OPEN = "open"
    CLOSED = "closed"
def position(number):
    return Position.OPEN if number == 1 else Position.CLOSED
`,
			"test_doors.py": `from doors import Position, position
def test_open():
    actual = position(1)
    assert actual == Position.OPEN
` + extra,
		}
	}
	after := files("")
	for _, tc := range []struct {
		removed string
		lost    bool
	}{
		{"actual != Position.CLOSED", false},
		{"position(2) == Position.CLOSED", true},
	} {
		before := files("    assert " + tc.removed + "\n")
		r := scanRevisions(t, before, after, "T504")
		if r.Run.Tests != 1 || r.Run.Unresolved != 0 || hasRule(r, "T504") != tc.lost {
			t.Errorf("removed %s: got %+v", tc.removed, r.Groups)
		}
	}
}

func TestRemovedChecksOnRetainedResult(t *testing.T) {
	base, after := map[string]string{}, map[string]string{}
	for i, files := range []map[string]string{base, after} {
		files["amount.go"] = `package p
func amount(n int) int { return n+1 }
type quote struct{ units int; unit string }
func Quote(n int) quote { return quote{n, "kg"} }
func (q quote) total() int { return q.units }
`
		files["amount.py"] = `def amount(n): return n+1
class Quote:
    def __init__(self, n):
        self.units = n
        self.unit = "kg"
    def total(self): return self.units
`
		goTest := "package p\nimport \"testing\"\n"
		pyTest := "from amount import amount, Quote\n"
		for _, tc := range []struct{ name, result, removed, retained string }{
			{"Duplicate", "amount(1)", "x == 2", "x == 2"},
			{"Implied", "amount(1)", "x > 0", "x == 2"},
			{"Alias", "amount(1)", "a == 2", "x == 2"},
			{"Property", "Quote(2)", `x.unit == "kg"`, "x.units == 2"},
			{"Unrelated", "Quote(2)", "amount(2) == 3", "x.units == 2"},
			{"Receiver", "Quote(2)", "Quote(3).total() == 3", "x.total() == 2"},
			{"Mixed", "amount(1)", "amount(2) == 3", "x == 2"},
			{"Interval", "amount(1)", "x < 9", "x > 1"},
		} {
			goTest += "func Test" + tc.name + "(t *testing.T){\n x := " + tc.result + "\n"
			pyTest += "def test_" + strings.ToLower(tc.name) + "():\n    x = " + tc.result + "\n"
			if i == 0 {
				if tc.name == "Mixed" {
					goTest += " if x <= 0 { t.Fatal() }\n"
					pyTest += "    assert x > 0\n"
				}
				if tc.name == "Alias" {
					goTest += " a := x\n"
					pyTest += "    a = x\n"
				}
				goTest += " if !(" + tc.removed + ") { t.Fatal() }\n"
				pyTest += "    assert " + tc.removed + "\n"
			}
			goTest += " if !(" + tc.retained + ") { t.Fatal() }\n}\n"
			pyTest += "    assert " + tc.retained + "\n"
		}
		files["amount_test.go"] = goTest
		files["test_amount.py"] = pyTest + "def test_presence():\n    x = amount(1)\n" +
			[]string{"    assert x is not None\n", ""}[i] + "    assert x == 2\n"
	}
	r := scanRevisions(t, base, after, "T501", "T504")
	if r.Run.Tests != 17 || r.Run.Checks != 17 || r.Run.Unresolved != 0 {
		t.Fatalf("tests=%d checks=%d unresolved=%d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	want := map[string]string{"TestInterval": "T501", "test_interval": "T501"}
	for _, name := range []string{"Property", "Unrelated", "Receiver", "Mixed"} {
		want["Test"+name] = "T504"
		want["test_"+strings.ToLower(name)] = "T504"
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if want[g.Test] != f.Rule.ID || f.Witness == nil {
				t.Fatalf("unexpected %s for %s with witness %+v", f.Rule.ID, g.Test, f.Witness)
			}
			if f.Rule.ID == "T501" {
				n, err := strconv.Atoi(f.Witness.Value)
				if !f.Witness.Validated || err != nil || n < 9 {
					t.Errorf("%s: %q does not violate the removed upper bound", g.Test, f.Witness.Value)
				}
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing revision evidence: %v", want)
	}
}

// An opaque call can check a result it receives, but cannot learn that
// result from an independent literal.
func TestRevisionHiddenConsumer(t *testing.T) {
	before, after := map[string]string{}, map[string]string{}
	want := map[string]bool{}
	for name, arg := range map[string]string{"empty": "None", "fraction": "1.5", "wide": "123456789012345678901234567890"} {
		for _, edit := range []struct {
			name, left, right string
			weak              bool
		}{
			{"independent", arg, arg, true},
			{"before", "result", arg, false},
			{"after", arg, "alias", false},
		} {
			id := "test_" + name + "_" + edit.name
			source := "from service import score\nfrom remote import audit\ndef " + id + "():\n    result = score(1)\n    alias = result\n    audit("
			before[id+".py"] = source + edit.left + ")\n    assert result > 1\n"
			after[id+".py"] = source + edit.right + ")\n    assert result >= 1\n"
			if edit.weak {
				want[id] = true
			}
		}
	}
	count := len(before)
	before["service.py"] = "def score(n): return n+1\n"
	after["service.py"] = before["service.py"]
	r := scanRevisions(t, before, after, "T501")
	if r.Run.Tests != count || r.Run.Checks != count || r.Run.Unresolved != count {
		t.Fatalf("tests=%d checks=%d unresolved=%d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] || f.Witness == nil || !f.Witness.Validated || f.Witness.Value != "1" {
				t.Fatalf("%s: unexpected replay %+v", g.Test, f.Witness)
			}
			delete(want, g.Test)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing replay for %v", want)
	}
}

func TestAwaitedForwarding(t *testing.T) {
	files := func(check string) map[string]string {
		return map[string]string{
			"service.py":      "def step(n): return n+1\nasync def read(n): return step(n)\n",
			"test_service.py": "import pytest\nfrom service import read\n@pytest.mark.asyncio\nasync def test_value():\n    result = await read(1)\n    assert result " + check + "\n",
		}
	}
	for _, tc := range []struct {
		check  string
		weaker bool
	}{{"> 0", true}, {"== 2", false}} {
		t.Run(tc.check, func(t *testing.T) {
			r := scanRevisions(t, files("== 2"), files(tc.check), "T501")
			if tc.weaker {
				if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
					t.Fatalf("want one replay, got %+v", r.Groups)
				}
				f := r.Groups[0].Findings[0]
				if f.Rule.ID != "T501" || f.Witness == nil || !f.Witness.Validated {
					t.Fatalf("unverified replay: %+v", f)
				}
			} else if len(r.Groups) != 0 {
				t.Fatalf("unchanged: %+v", r.Groups)
			}
		})
	}
}
