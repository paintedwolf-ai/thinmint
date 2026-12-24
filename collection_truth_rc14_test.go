package main

import (
	"os"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestRC14CollectionLiteralTruthiness(t *testing.T) {
	pySrc := `def test_nonempty_list():
    assert [1]

def test_concrete_with_splat():
    items = compute()
    assert [1, *items]

def test_nonempty_tuple():
    assert (1,)

def test_empty_list():
    assert []

def test_comment_only_list():
    assert [
        # still empty
    ]

def test_splat_only_list():
    items = compute()
    assert [*items]

def test_splat_only_tuple():
    items = compute()
    assert (*items,)
`
	jsSrc := `import assert from 'node:assert';
import { test } from 'vitest';

test('js spread array is always truthy', () => {
  const items = compute();
  assert.ok([...items]);
});
`
	rbSrc := `require "minitest/autorun"

class CollectionTruthTest < Minitest::Test
  def test_ruby_splat_array_is_always_truthy
    items = compute()
    assert [*items]
  end
end
`
	dir := initIdentityRepo(t, map[string]string{
		"test_collection_truth.py":      pySrc,
		"collection_truth.test.ts":      jsSrc,
		"test/collection_truth_test.rb": rbSrc,
	})

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 7 {
		t.Fatalf("discovered %d tests, want 7", rep.Run.Tests)
	}
	requireUnsupportedSurfaces(t, rep.Run.Unsupported, "ts", "rb")

	got := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" {
				got[g.Test] = true
			}
		}
	}

	for _, pos := range []string{
		"test_nonempty_list",
		"test_concrete_with_splat",
		"test_nonempty_tuple",
	} {
		if !got[pos] {
			t.Errorf("positive %s did not report T405 (got=%v)", pos, got)
		}
	}
	for _, ctrl := range []string{
		"test_empty_list",
		"test_comment_only_list",
		"test_splat_only_list",
		"test_splat_only_tuple",
	} {
		if got[ctrl] {
			t.Errorf("control %s unexpectedly reported T405", ctrl)
		}
	}
}

func TestCollectionAdvice(t *testing.T) {
	files := map[string]string{
		"product.py": "def status():\n    return 42\n",
		"test_status.py": `import unittest
from product import status

def test_pair():
    assert (status() == 42, "wrong status")

def test_condition():
    assert status() == 42, "wrong status"

def test_set():
    assert {status() == 42}

def test_values():
    assert (1, 2, 3)

class TestStatus(unittest.TestCase):
    def test_list(self):
        self.assertTrue([1, True], [1.0, 1])

    def test_keyword(self):
        self.assertTrue(expr=(status() == 42, "wrong status"))

    def test_separate(self):
        self.assertTrue(status() == 42, "wrong status")
`,
		"status_test.go": `package sample

import "testing"

func TestConstant(t *testing.T) {
	if 1 != 1 {
		t.Fatal("unequal")
	}
}
`,
	}
	report := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Rules: []string{"T405"}, Workers: 1})
	if len(report.Run.Errors) > 0 || report.Run.Truncated != 0 {
		t.Fatalf("scan errors %v, truncations %d", report.Run.Errors, report.Run.Truncated)
	}
	if report.Run.Tests != 8 || report.Run.Checks != 8 {
		t.Fatalf("got %d tests, %d checks", report.Run.Tests, report.Run.Checks)
	}
	const collection = "collection_literal"
	want := map[string]string{
		"test_pair":    collection,
		"test_set":     collection,
		"test_values":  collection,
		"test_list":    collection,
		"test_keyword": collection,
		"TestConstant": "default",
	}
	for _, g := range report.Groups {
		variant, ok := want[g.Test]
		if !ok || g.Incomplete || len(g.Findings) != 1 {
			t.Errorf("unexpected group for %s, incomplete=%t findings=%d", g.Test, g.Incomplete, len(g.Findings))
			continue
		}
		delete(want, g.Test)
		f := g.Findings[0]
		if f.AdviceVariant != variant || f.Recommendation == "" {
			t.Errorf("%s: got advice %q, want %q", g.Test, f.AdviceVariant, variant)
		}
		if variant == collection && (f.Witness == nil || f.Witness.Cause != collection) {
			t.Errorf("%s: unexpected witness %+v", g.Test, f.Witness)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing findings for %v", want)
	}
}
