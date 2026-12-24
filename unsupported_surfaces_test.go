package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func requireUnsupportedSurfaces(t *testing.T, got []engine.UnsupportedFiles, wantLangs ...string) {
	t.Helper()
	gotMap := map[string]engine.UnsupportedFiles{}
	for _, u := range got {
		if u.Language == "" || u.Reason == "" || u.Files <= 0 {
			t.Errorf("incomplete unsupported surface record: %+v", u)
		}
		gotMap[u.Language] = u
	}
	for _, lang := range wantLangs {
		if _, ok := gotMap[lang]; !ok {
			t.Errorf("missing unsupported surface %q in %+v", lang, got)
		}
	}
	if len(gotMap) != len(wantLangs) {
		t.Errorf("unsupported surfaces = %+v, want exact languages %v", got, wantLangs)
	}
}

// TestVariadicNeedlesAreAllConstraints scans string checks whose extra
// arguments are further needles or another constraint, not a message.
func TestVariadicNeedlesAreAllConstraints(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  map[string]bool
	}{
		{"pest", map[string]string{
			"src/Prod.php": "<?php\nnamespace Shop;\nclass Prod {\n  public static function tag(string $x): string { return 'red!'; }\n  public static function map(string $x): array { return ['red' => 1]; }\n}\n",
			"tests/TagTest.php": `<?php
use Shop\Prod;
it('one needle', function () { expect(Prod::tag('red'))->toContain('red'); });
it('many needles', function () { expect(Prod::tag('red'))->toContain('red', '!'); });
it('one key', function () { expect(Prod::map('red'))->toHaveKey('red'); });
it('key with value', function () { expect(Prod::map('red'))->toHaveKey('red', 1); });
`}, map[string]bool{"one needle": true, "many needles": false, "one key": true, "key with value": false}},
		{"rspec", map[string]string{
			"prod.rb": "def tag(x)\n  \"#{x}!\"\nend\n",
			"tag_spec.rb": `require_relative 'prod'
RSpec.describe 'tag' do
  it 'one needle' do
    expect(tag('red')).to include('red')
  end
  it 'many needles' do
    expect(tag('red')).to include('red', '!')
  end
  it 'whole collection' do
    expect(tag('red')).to contain_exactly('red', '!')
  end
end
`}, map[string]bool{"one needle": true, "many needles": false, "whole collection": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := lossScan(t, nil, tc.files)
			wantUnsupported := map[string]string{"pest": "php", "rspec": "rb"}[tc.name]
			if rep.Run.Tests != 0 || len(rep.Groups) != 0 {
				t.Fatalf("unsupported framework %s unexpectedly analyzed tests=%d groups=%+v", tc.name, rep.Run.Tests, rep.Groups)
			}
			requireUnsupportedSurfaces(t, rep.Run.Unsupported, wantUnsupported)
		})
	}
}

// A caught failure call rescues a test only when the call does nothing but
// throw. One that marks the test failed first leaves no successful path.
func TestCaughtFailureCallsFollowTheFailureMode(t *testing.T) {
	cs := func(using, attr string) string {
		return "using System;\nusing " + using + ";\npublic class CaughtTests {\n  [" + attr + "] public void Swallowed() {\n    try { Assert.Fail(\"no\"); } catch (Exception) { }\n  }\n}\n"
	}
	cpp := func(include, call string) string {
		return "#include <" + include + ">\nTEST_CASE(\"swallowed\") {\n  try { " + call + "; } catch (...) { }\n}\n"
	}
	jvm := func(imports, decl, catch string) string {
		return imports + "class CaughtTest {\n  @Test " + decl + " swallowed() {\n    try { fail(\"no\"); } catch (" + catch + ") { }\n  }\n}\n"
	}
	const catch2, doctest = "catch2/catch_test_macros.hpp", "doctest/doctest.h"
	for _, c := range []struct {
		name, path, src string
		rescued         bool
	}{
		{"xunit throws", "CaughtTests.cs", cs("Xunit", "Fact"), true},
		{"mstest throws", "CaughtTests.cs", cs("Microsoft.VisualStudio.TestTools.UnitTesting", "TestMethod"), true},
		{"nunit records", "CaughtTests.cs", cs("NUnit.Framework", "Test"), false},
		{"junit5 throws", "CaughtTest.java", jvm("import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\n", "void", "Throwable e"), true},
		{"kotlin throws", "CaughtTest.kt", jvm("import kotlin.test.*\n", "fun", "e: Throwable"), true},
		{"catch2 plain throw", "caught_test.cpp", cpp(catch2, "throw 1"), true},
		{"catch2 FAIL records", "caught_test.cpp", cpp(catch2, `FAIL("no")`), false},
		{"catch2 REQUIRE records", "caught_test.cpp", cpp(catch2, "REQUIRE(false)"), false},
		{"doctest plain throw", "caught_test.cpp", cpp(doctest, "throw 1"), true},
		{"doctest FAIL records", "caught_test.cpp", cpp(doctest, `FAIL("no")`), false},
		{"doctest REQUIRE records", "caught_test.cpp", cpp(doctest, "REQUIRE(false)"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			idx := index.New(map[string]bool{c.path: true}, frameworks.Builtin())
			if err := idx.Add(c.path, []byte(c.src)); err != nil {
				t.Fatalf("Add(%s): %v", c.path, err)
			}
			if got := idx.Open().Tests(c.path); len(got) != 0 {
				t.Fatalf("unsupported surface %s unexpectedly lowered %d tests", c.path, len(got))
			}
		})
	}
}
