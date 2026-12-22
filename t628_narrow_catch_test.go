package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestT628NarrowCatchHandlerUncertainty accounts for the three narrow-handler
// T628 inputs (Ruby `rescue Exception`, PHP `catch (\Exception $e)`, and C++
// `catch (const std::exception&)`) independently from the resolved catch-all
// controls in rules/origins.yaml. Because narrow catch handlers currently
// record a construct unknown and `complete: [checks, test]` preserves Unknown
// instead of returning False, T628 must evaluate to Unknown (neither a false
// finding nor a false clear) on these inputs.
func TestT628NarrowCatchHandlerUncertainty(t *testing.T) {
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		file     string
		testName string
		src      string
	}{
		{
			name:     "rb_narrow_exception",
			file:     "ef_spec.rb",
			testName: "flag after",
			src: `RSpec.describe 'ef' do
  it 'flag after' do
    caught = false
    begin
      parse('{')
    rescue Exception
      caught = true
    end
    expect(caught).to eq(true)
  end
end
`,
		},
		{
			name:     "php_narrow_exception",
			file:     "EfTest.php",
			testName: "EfTest::testFlagAfter",
			src: `<?php
use PHPUnit\Framework\TestCase;
class EfTest extends TestCase {
  public function testFlagAfter(): void {
    $caught = false;
    try {
      parse('{');
    } catch (\Exception $e) {
      $caught = true;
    }
    $this->assertTrue($caught);
  }
}
`,
		},
		{
			name:     "cpp_narrow_std_exception",
			file:     "ef_test.cc",
			testName: "EfSuite.FlagAfter",
			src: `#include <stdexcept>
#include <gtest/gtest.h>
TEST(EfSuite, FlagAfter) {
  bool caught = false;
  try {
    parse("{");
  } catch (const std::exception&) {
    caught = true;
  }
  EXPECT_TRUE(caught);
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{tc.file: tc.src})
			why, err := engine.ExplainRule(plan, engine.Options{}, "T628", tc.file+"::"+tc.testName)
			if err != nil {
				t.Fatalf("ExplainRule(T628, %s): %v", tc.name, err)
			}
			if len(why.Bindings) == 0 {
				t.Fatalf("%s: expected at least 1 candidate path binding, got none", tc.name)
			}
			sawUnknown := false
			for _, b := range why.Bindings {
				if b.Truth == query.True {
					t.Fatalf("%s: narrow catch handler must not produce a certain T628 match; bindings=%+v", tc.name, why.Bindings)
				}
				if b.Truth == query.Unknown {
					sawUnknown = true
				}
			}
			if !sawUnknown {
				t.Fatalf("%s: expected Unknown from narrow catch handler completeness guard, got bindings=%+v", tc.name, why.Bindings)
			}
		})
	}
}
