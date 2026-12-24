package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestResultRevisionAcrossAdapters(t *testing.T) {
	base := map[string]string{
		"go.mod": "module demo\n\ngo 1.23\n",
		"render.go": `package demo
func render(n int) string { return "ab" }`,
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }
func TestChanged(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }
func TestUnresolved(t *testing.T){ old := unknownRender(1); if old != "ab" { t.Fatal() } }`,
		"prod.py":        "def render(n):\n    return 'ab'\n",
		"test_render.py": "from prod import render\ndef test_render():\n    old = render(1)\n    assert old == 'ab'\ndef test_changed():\n    old = render(1)\n    assert old == 'ab'\ndef test_unresolved():\n    old = unknown_render(1)\n    assert old == 'ab'\n",
		"render.rs": `#[test] fn render_test(){let old = render(1); assert_eq!(old,"ab");}
#[test] fn changed(){let old = render(1); assert_eq!(old,"ab");}`,
	}
	now := map[string]string{
		"go.mod":    base["go.mod"],
		"render.go": base["render.go"],
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ value := render(1); if len(value) != 2 { t.Fatal() } }
func TestChanged(t *testing.T){ value := render(2); if len(value) != 2 { t.Fatal() } }
func TestUnresolved(t *testing.T){ value := unknownRender(1); if len(value) != 2 { t.Fatal() } }`,
		"prod.py":        base["prod.py"],
		"test_render.py": "from prod import render\ndef test_render():\n    value = render(1)\n    assert len(value) == 2\ndef test_changed():\n    value = render(2)\n    assert len(value) == 2\ndef test_unresolved():\n    value = unknown_render(1)\n    assert len(value) == 2\n",
		"render.rs": `#[test] fn render_test(){let value: String = render(1); assert_eq!(value.len(),2);}
#[test] fn changed(){let value: String = render(2); assert_eq!(value.len(),2);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "render.test." + ext
		if ext == "js" {
			base[file] = `it("render",()=>{const old=String("ab"); expect(old).toEqual("ab")})
it("changed",()=>{const old=String("ab"); expect(old).toEqual("ab")})`
			now[file] = `it("render",()=>{const value=String("ab"); expect(value.length).toBe(2)})
it("changed",()=>{const value=String("cd"); expect(value.length).toBe(2)})`
		} else {
			base[file] = `it("render",()=>{const old=render(1); expect(old).toEqual("ab")})
it("changed",()=>{const old=render(1); expect(old).toEqual("ab")})`
			now[file] = `it("render",()=>{const value: string = render(1); expect(value.length).toBe(2)})
it("changed",()=>{const value: string = render(2); expect(value.length).toBe(2)})`
		}
	}
	r := scanRevisions(t, base, now, "T654")
	supported := map[string]bool{"render_test.go": true, "test_render.py": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !strings.Contains(strings.ToLower(g.Test), "render") || !supported[g.Declaration.Path] || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected finding in %s: %+v", g.Test, f)
			}
			delete(supported, g.Declaration.Path)
			var alt string
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || len(alt) != 2 || alt == "ab" {
				t.Errorf("%s: invalid witness %+v", g.Test, f.Witness)
			}
		}
	}
	for file := range supported {
		t.Errorf("missing length replacement in %s, run %+v", file, r.Run)
	}
	for _, lang := range []string{"rs", "js", "ts", "tsx"} {
		if !slices.ContainsFunc(r.Run.Unsupported, func(u engine.UnsupportedFiles) bool { return u.Language == lang && u.Reason != "" }) {
			t.Errorf("expected unsupported language %q reported, got %+v", lang, r.Run.Unsupported)
		}
	}
}

func TestSequenceRevisionRequiresPreservation(t *testing.T) {
	base := map[string]string{"prod.py": "def render(n):\n    return [n, n + 1]\n\ndef other(n):\n    return [n, n + 1]\n"}
	now := map[string]string{"prod.py": base["prod.py"]}
	for name, body := range map[string]string{
		"membership":   "assert 1 in x",
		"presence":     "assert x is not None",
		"reversed":     "assert 2 == len(x)\n    assert 1 in x",
		"joint":        "assert 1 in x\n    assert len(x)==2",
		"changed":      "assert 3 in x",
		"incompatible": "assert len(x)==3",
		"retained":     "assert len(x)==2\n    assert x == [1,2]",
		"escaped":      "verify(x)\n    assert len(x)==2",
		"other":        "x = other(1)\n    assert len(x)==2",
		"ambiguous":    "y = render(1)\n    assert len(y)==2",
		"guarded":      "if enabled():\n        assert len(x)==2",
	} {
		file := "test_" + name + ".py"
		head := "from prod import render, other\ndef test_" + name + "():\n    x = render(1)\n    "
		base[file] = head + "assert x == [1,2]\n"
		now[file] = head + body + "\n"
	}
	want := map[string]bool{"test_membership": true, "test_presence": true, "test_joint": true, "test_reversed": true}
	r := scanRevisions(t, base, now, "T501", "T504", "T653", "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] || f.Rule.ID != "T654" || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			delete(want, g.Test)
			var alt []int
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == nil || slices.Equal(alt, []int{1, 2}) || g.Test != "test_presence" && !slices.Contains(alt, 1) || (g.Test == "test_joint" || g.Test == "test_reversed") && len(alt) != 2 {
				t.Errorf("invalid admitted sequence for %s: %+v", g.Test, f.Witness)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v, run %+v", want, r.Run)
	}
}

func TestRevisionUnsupportedWebSurfaces(t *testing.T) {
	base, now := map[string]string{}, map[string]string{}
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "list.test." + ext
		base[file] = `it("value",()=>{const x=sort([2,1]); expect(x).toEqual([1,2])})`
		now[file] = `it("value",()=>{const y=sort([2,1]); expect(y).toContain(1)})`
	}
	r := scanRevisions(t, base, now, "T654")
	if r.Run.Tests != 0 || len(r.Groups) != 0 {
		t.Fatalf("expected 0 tests and 0 findings for unsupported web surfaces, got tests=%d groups=%d", r.Run.Tests, len(r.Groups))
	}
	for _, lang := range []string{"js", "ts", "tsx"} {
		if !slices.ContainsFunc(r.Run.Unsupported, func(u engine.UnsupportedFiles) bool { return u.Language == lang && u.Reason != "" }) {
			t.Errorf("expected unsupported language %q reported, got %+v", lang, r.Run.Unsupported)
		}
	}
}

func TestRevisionReplaysAllTextChecks(t *testing.T) {
	base := map[string]string{"prod.py": "def render(n):\n    return 'good'\n"}
	now := map[string]string{"prod.py": base["prod.py"]}
	for name, checks := range map[string]string{
		"partial":   "assert len(s) == 4\n    assert 'oo' in s",
		"fixed":     "assert len(s) == 4\n    assert 'good' in s",
		"different": "assert len(s) == 4\n    assert 'ba' in s",
		"scalar":    "assert 'oo' in s",
		"retained":  "assert len(s) == 4\n    assert s == 'good'",
	} {
		file := "test_" + name + ".py"
		head := "from prod import render\ndef test_" + name + "():\n    s = render(1)\n    "
		base[file] = head + "assert s == 'good'\n"
		now[file] = head + checks + "\n"
	}
	want := map[string]string{"test_partial": "T654", "test_scalar": "T501"}
	r := scanRevisions(t, base, now, "T501", "T504", "T653", "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != want[g.Test] || f.Witness == nil {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			delete(want, g.Test)
			alt := f.Witness.Value
			if g.Test == "test_partial" && (json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || len(alt) != 4) {
				t.Fatalf("invalid length witness %+v", f.Witness)
			}
			if !strings.Contains(alt, "oo") || alt == "good" {
				t.Errorf("%s alternative %q violates the witness contract", g.Test, alt)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v, run %+v", want, r.Run)
	}
}

func TestReversedLengthRevision(t *testing.T) {
	files := func(edited bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "from lib import render\n"
		for name, condition := range map[string]string{
			"Exact":    "2 == len(x)",
			"Minimum":  "1 < len(x)",
			"TooLong":  "3 == len(x)",
			"TooShort": "2 > len(x)",
			"Guarded":  "2 == len(x)",
			"Inexact":  "9007199254740992 > len(x)",
		} {
			if !edited {
				condition = `x == "ab"`
			}
			goCheck, pyCheck := "if !("+condition+") { t.Fatal() }", "assert "+condition
			if edited && name == "Guarded" {
				goCheck = "if enabled() {" + goCheck + "}"
				pyCheck = "if enabled():\n        " + pyCheck
			}
			g += "func Test" + name + "(t *testing.T){x:=render(1); " + goCheck + "}\n"
			p += "def test_" + name + "():\n    x=render(1)\n    " + pyCheck + "\n"
		}
		return map[string]string{
			"lib.go":      "package p\nfunc render(n int) string {return \"ab\"}\n",
			"lib.py":      "def render(n): return 'ab'\n",
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T654")
	want := map[string]bool{"TestExact": true, "test_Exact": true, "TestMinimum": true, "test_Minimum": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			var alt string
			if !want[g.Test] || f.Witness == nil || json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == "ab" || len(alt) < 2 || strings.HasSuffix(g.Test, "Exact") && len(alt) != 2 {
				t.Errorf("unexpected result in %s with witness %+v", g.Test, f.Witness)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing weaker checks %v", want)
	}
}
