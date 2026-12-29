package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestUntouchedFilePairing568(t *testing.T) {
	hasAmbig := func(warnings []string, path string) bool {
		for _, w := range warnings {
			if strings.Contains(w, path) && strings.Contains(w, "no unique comparable base") {
				return true
			}
		}
		return false
	}

	t.Run("untouched_file_untouched_helper_old_no_warning", func(t *testing.T) {
		files := map[string]string{
			"helper.py":     "def compute(x):\n    return x + 1\n",
			"test_keep.py":  "from helper import compute\n\ndef test_ok():\n    assert compute(1) == compute(1)\n",
			"test_other.py": "def test_other():\n    assert 1 == 1\n",
		}
		after := map[string]string{
			"helper.py":     files["helper.py"],
			"test_keep.py":  files["test_keep.py"],
			"test_other.py": "def test_other():\n    assert 2 == 2\n",
		}
		r := scanRevisions(t, files, after, "T404")
		if hasAmbig(r.Run.Warnings, "test_keep.py") {
			t.Fatalf("unexpected ambiguous warning on untouched file: %v", r.Run.Warnings)
		}
		for _, g := range r.Groups {
			if g.Declaration.Path == "test_keep.py" {
				t.Fatalf("untouched file with untouched helper should not be selected as changed: %+v", g)
			}
		}
	})

	t.Run("untouched_file_changed_helper_stays_new", func(t *testing.T) {
		base := map[string]string{
			"helper.py":    "def val():\n    return 1\n",
			"test_keep.py": "from helper import val\n\ndef test_same():\n    _ = val()\n    assert 1 == 1\n",
		}
		after := map[string]string{
			"helper.py":    "def val():\n    return 2\n",
			"test_keep.py": base["test_keep.py"],
		}
		r := scanRevisions(t, base, after, "T405")
		if hasAmbig(r.Run.Warnings, "test_keep.py") {
			t.Fatalf("unexpected ambiguous warning on untouched file: %v", r.Run.Warnings)
		}
		found := false
		for _, g := range r.Groups {
			if g.Declaration.Path == "test_keep.py" {
				found = true
				if g.Change != "dependency" {
					t.Fatalf("expected change=dependency on untouched file with changed helper, got %q", g.Change)
				}
			}
		}
		if !found {
			t.Fatalf("expected untouched file with changed helper to be evaluated, got groups=%+v", r.Groups)
		}
	})

	t.Run("untouched_file_pairs_when_another_file_unreadable", func(t *testing.T) {
		untouched := "import pytest\n@pytest.mark.parametrize('x', [1, 2])\ndef test_u(x):\n    assert x > 0\n"
		base := map[string]string{
			"test_keep.py": untouched,
			"test_bad.py":  "def test_b():\n    assert 1 == 1\n",
		}
		after := map[string]string{
			"test_keep.py": untouched,
			"test_bad.py":  "def test_b(\n", // syntax error / unreadable in current
		}
		r := scanRevisions(t, base, after, "T404")
		if hasAmbig(r.Run.Warnings, "test_keep.py") {
			t.Fatalf("untouched file must not be marked ambiguous when another file fails to parse: %v", r.Run.Warnings)
		}
		for _, g := range r.Groups {
			if g.Declaration.Path == "test_keep.py" && g.AmbiguousBase {
				t.Fatalf("untouched file group must not have AmbiguousBase=true: %+v", g)
			}
		}
	})

	t.Run("moved_file_or_one_byte_edit_unchanged", func(t *testing.T) {
		dir, id := stageFixtureDir(t,
			map[string]string{"test_old.py": "def test_mv():\n    assert result() == 1\n"},
			map[string]string{"test_new.py": "def test_mv():\n    assert result() == 1\n"},
		)
		if err := os.Remove(filepath.Join(dir, "test_old.py")); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", "-A")
		t.Chdir(dir)
		plan := bundledPlanForTests(t)
		r := mustScan(t, plan, engine.Options{Base: "HEAD", Severity: "low", Rules: []string{"T404"}, Workers: 2})
		if r.Run.Base != id {
			t.Fatalf("wrong base %q", r.Run.Base)
		}
		// One-byte edit control
		r2 := scanRevisions(t,
			map[string]string{"test_a.py": "def test_a():\n    assert 1 == 1\n"},
			map[string]string{"test_a.py": "def test_a():\n    assert 2 == 2\n"},
			"T405",
		)
		foundMod := false
		for _, g := range r2.Groups {
			if g.Declaration.Path == "test_a.py" && g.Change == "modified" {
				foundMod = true
			}
		}
		if !foundMod {
			t.Fatalf("expected one-byte edit to be marked modified, got %+v", r2.Groups)
		}
	})

	t.Run("table_with_doubled_rows_in_untouched_file_pairs", func(t *testing.T) {
		untouched := "import pytest\n@pytest.mark.parametrize('x', [1, 1, 2])\ndef test_dup(x):\n    assert x > 0\n"
		base := map[string]string{
			"test_tbl.py":   untouched,
			"test_other.py": "def test_o():\n    assert 1 == 1\n",
		}
		after := map[string]string{
			"test_tbl.py":   untouched,
			"test_other.py": "def test_o():\n    assert 2 == 2\n",
		}
		r := scanRevisions(t, base, after, "T404")
		if hasAmbig(r.Run.Warnings, "test_tbl.py") {
			t.Fatalf("table with doubled rows in untouched file must not warn ambiguous: %v", r.Run.Warnings)
		}
		for _, g := range r.Groups {
			if g.Declaration.Path == "test_tbl.py" {
				t.Fatalf("untouched table with doubled rows should not be selected as changed: %+v", g)
			}
		}
	})
}
