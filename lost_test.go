package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestResultRevisionAcrossAdapters(t *testing.T) {
	base := map[string]string{
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }
func TestChanged(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }`,
		"test_render.py": "def test_render():\n    old = render(1)\n    assert old == 'ab'\ndef test_changed():\n    old = render(1)\n    assert old == 'ab'\n",
		"render.rs": `#[test] fn render_test(){let old = render(1); assert_eq!(old,"ab");}
#[test] fn changed(){let old = render(1); assert_eq!(old,"ab");}`,
	}
	now := map[string]string{
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ value := render(1); if len(value) != 2 { t.Fatal() } }
func TestChanged(t *testing.T){ value := render(2); if len(value) != 2 { t.Fatal() } }`,
		"test_render.py": "def test_render():\n    value = render(1)\n    assert len(value) == 2\ndef test_changed():\n    value = render(2)\n    assert len(value) == 2\n",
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
	t.Run("undeclared", func(t *testing.T) {
		for _, file := range []string{"render_test.go", "test_render.py"} {
			staysOpen(t, scanRevisions(t, map[string]string{file: base[file]}, map[string]string{file: now[file]}, "T654"), "T654")
		}
	})
	before, after := maps.Clone(base), maps.Clone(now)
	for _, files := range []map[string]string{before, after} {
		files["render.go"] = "package demo\nfunc render(n int) string { return \"abab\"[:2*n] }\n"
		files["render.py"] = "def render(n):\n    return 'abab'[:2*n]\n"
		files["test_render.py"] = "from render import render\n" + files["test_render.py"]
	}
	r := scanRevisions(t, before, after, "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !strings.Contains(strings.ToLower(g.Test), "render") || base[g.Declaration.Path] == "" || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected finding in %s: %+v", g.Test, f)
			}
			delete(base, g.Declaration.Path)
			var alt string
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || len(alt) != 2 || alt == "ab" {
				t.Errorf("%s: invalid witness %+v", g.Test, f.Witness)
			}
		}
	}
	for file := range base {
		if whereOn(t, file, "a check of the length") == nil {
			continue
		}
		t.Errorf("missing length replacement in %s, run %+v", file, r.Run)
	}
}

func TestSequenceRevisionRequiresPreservation(t *testing.T) {
	const prod = "def render(n):\n    return [n, n + 1]\n\ndef other(n):\n    return [n + 1, n]\n\ndef enabled(n=1):\n    return n > 0\n"
	base, now := map[string]string{"prod.py": prod}, map[string]string{"prod.py": prod}
	for name, body := range map[string]string{
		"membership":   "assert 1 in x",
		"presence":     "assert x is not None",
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
		// The package checks is not part of the project.
		head := "from checks import verify\nfrom prod import enabled, other, render\n\ndef test_" + name + "():\n    x = render(1)\n    "
		base[file] = head + "assert x == [1,2]\n"
		now[file] = head + body + "\n"
	}
	want := map[string]bool{"test_membership": true, "test_presence": true, "test_joint": true}
	r := scanRevisions(t, base, now, "T501", "T504", "T653", "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] || f.Rule.ID != "T654" || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			delete(want, g.Test)
			var alt []int
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == nil || slices.Equal(alt, []int{1, 2}) || g.Test != "test_presence" && !slices.Contains(alt, 1) || g.Test == "test_joint" && len(alt) != 2 {
				t.Errorf("invalid admitted sequence for %s: %+v", g.Test, f.Witness)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v, run %+v", want, r.Run)
	}
}

func TestRevisionReferenceAndValueEquality(t *testing.T) {
	base, now := map[string]string{}, map[string]string{}
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "list.test." + ext
		base[file] = `it("value",()=>{const x=sort([2,1]); expect(x).toEqual([1,2])})
it("reference",()=>{const x=sort([2,1]); expect(x).toBe([1,2])})
it("input",()=>{const x=sort([2,1]); expect(x).toEqual([1,2])})
it("exact",()=>{const x=sort([2,1]); expect(x).toEqual([1,2])})`
		now[file] = `it("value",()=>{const y=sort([2,1]); expect(y).toContain(1)})
it("reference",()=>{const y=sort([2,1]); expect(y).toContain(1)})
it("input",()=>{const y=sort([2,3]); expect(y).toContain(1)})
it("exact",()=>{const y=sort([2,1]); expect(y).toContain(1); expect(y).toEqual([1,2])})`
	}
	r := scanRevisions(t, base, now, "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if g.Test != "value" || base[g.Declaration.Path] == "" || f.Witness == nil {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			delete(base, g.Declaration.Path)
			var alt []int
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || !slices.Contains(alt, 1) || slices.Equal(alt, []int{1, 2}) {
				t.Errorf("invalid witness %+v", f.Witness)
			}
		}
	}
	for file := range base {
		t.Errorf("missing membership loss in %s, run %+v", file, r.Run)
	}
}

func TestRevisionReplaysAllTextChecks(t *testing.T) {
	const prod = "def render(n):\n    return 'g' + 'o' * (n + 1) + 'd'\n"
	base, now := map[string]string{"prod.py": prod}, map[string]string{"prod.py": prod}
	for name, checks := range map[string]string{
		"partial":   "assert len(s) == 4\n    assert 'oo' in s",
		"fixed":     "assert len(s) == 4\n    assert 'good' in s",
		"different": "assert len(s) == 4\n    assert 'ba' in s",
		"scalar":    "assert 'oo' in s",
		"retained":  "assert len(s) == 4\n    assert s == 'good'",
	} {
		file := "test_" + name + ".py"
		head := "from prod import render\n\ndef test_" + name + "():\n    s = render(1)\n    "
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
