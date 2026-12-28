package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestRC12DoubleClaims(t *testing.T) {
	prod := `def compute():
    return 1
`
	src := `from unittest.mock import MagicMock, Mock
from prod import compute

def test_misspelled_magicmock_assertion():
    store = MagicMock()
    store.put.asert_called_once_with("k")

def test_spec_mock_control():
    store = Mock(spec=dict)
    store.put.asert_called_once_with("k")

def test_discarded_comparison():
    compute() == 1
`
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "prod.py"), []byte(prod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_rc12.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	testgit.IsolateProcess(t)

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	byTest := map[string]map[string]bool{}
	for _, g := range rep.Groups {
		if byTest[g.Test] == nil {
			byTest[g.Test] = map[string]bool{}
		}
		for _, f := range g.Findings {
			byTest[g.Test][f.Rule.ID] = true
		}
	}

	if byTest["test_misspelled_magicmock_assertion"]["T408"] {
		t.Errorf("test_misspelled_magicmock_assertion: default Mock rejects asert_* with AttributeError, must not report T408 (%v)", byTest["test_misspelled_magicmock_assertion"])
	}
	if byTest["test_spec_mock_control"]["T408"] {
		t.Errorf("test_spec_mock_control: spec mock should stay unknown, not report T408 (%v)", byTest["test_spec_mock_control"])
	}
	if !byTest["test_discarded_comparison"]["T408"] {
		t.Errorf("test_discarded_comparison: expected T408, got %v", byTest["test_discarded_comparison"])
	}
}
