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

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 9 {
		t.Fatalf("discovered %d tests, want 9", rep.Run.Tests)
	}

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
		"js spread array is always truthy",
		"CollectionTruthTest::test_ruby_splat_array_is_always_truthy",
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
