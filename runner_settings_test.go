package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const (
	plainTest  = "from shop import total\n\ndef test_total():\n    assert total(1) == 2\n"
	asyncTest  = "from shop import total\n\nasync def test_total():\n    assert total(1) == 2\n"
	markedTest = "import pytest\nfrom shop import total\n\n@pytest.mark.slow\ndef test_total():\n    assert total(1) == 2\n"
	shopSource = "def total(n):\n    return n + 1\n"
)

// What the runner reads from its settings decides what a test below them means.
func TestSettingsOfTheRunnerReachTheScan(t *testing.T) {
	for name, c := range map[string]struct {
		file, settings, test string
		unresolved           int
		warns                bool // the settings cannot be read
	}{
		"async tests run":           {"pytest.ini", "[pytest]\nasyncio_mode = auto\n", asyncTest, 0, false},
		"async tests do not run":    {"pytest.ini", "[pytest]\nasyncio_mode = strict\n", asyncTest, 1, false},
		"another section":           {"pytest.ini", "[other]\nasyncio_mode = auto\n", asyncTest, 1, false},
		"no settings":               {"README", "asyncio_mode = auto\n", asyncTest, 1, false},
		"a line without a value":    {"pytest.ini", "[pytest]\nasyncio_mode auto\n", asyncTest, 1, true},
		"broken, and not asked for": {"pytest.ini", "[pytest]\nasyncio_mode auto\n", plainTest, 0, true},
		"larger than is read":       {"pytest.ini", "[pytest]\nasyncio_mode = auto\n" + strings.Repeat("# filler\n", 5<<20/9), asyncTest, 1, true},
		"empty":                     {"pytest.ini", "", asyncTest, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{"shop.py": shopSource, "test_shop.py": c.test, c.file: c.settings})
			r := scanCurrent(t, engine.Options{Severity: "low"})
			if r.Run.Tests != 1 || r.Run.Unresolved != c.unresolved {
				t.Errorf("%d of %d tests are incomplete, want %d of 1: %+v", r.Run.Unresolved, r.Run.Tests, c.unresolved, r.Run.Unknowns.Causes)
			}
			warned := slices.ContainsFunc(r.Run.Warnings, func(w string) bool { return strings.HasPrefix(w, c.file+": ") })
			if warned != c.warns {
				t.Errorf("a warning about %s: %t, want %t: %q", c.file, warned, c.warns, r.Run.Warnings)
			}
		})
	}
}

// A test is looked at again if only the settings changed what it means.
func TestAChangeOfTheRunnerSettingsSelectsItsTests(t *testing.T) {
	const strict, auto = "[pytest]\nasyncio_mode = strict\n", "[pytest]\nasyncio_mode = auto\n"
	const marks = "[pytest]\nmarkers =\n"
	for name, c := range map[string]struct {
		before, after, test string
		selected            bool
	}{
		"async tests run now":       {strict, auto, asyncTest, true},
		"async tests run no longer": {auto, strict, asyncTest, true},
		"no async test":             {strict, auto, plainTest, false},
		"only a remark":             {auto, "# for all\n" + auto, asyncTest, false},
		"the mark is declared":      {marks + "    net\n", marks + "    net\n    slow\n", markedTest, true},
		"another mark is declared":  {marks + "    net\n", marks + "    net\n    slower\n", markedTest, false},
	} {
		t.Run(name, func(t *testing.T) {
			base := map[string]string{"shop.py": shopSource, "test_shop.py": c.test, "pytest.ini": c.before}
			scanRevisions(t, base, map[string]string{"pytest.ini": c.after})
			r := scanCurrent(t, engine.Options{Base: "HEAD", Severity: "low", Diagnostics: true})
			selected := len(r.Diagnostics) == 1 && r.Diagnostics[0].Change == "dependency"
			if selected != c.selected || !selected && len(r.Diagnostics) != 0 {
				t.Errorf("selected as a dependency: %t, want %t: %+v", selected, c.selected, r.Diagnostics)
			}
		})
	}
}
