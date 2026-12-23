package main

import (
	"path"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestTF10ExpectedFailure(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T626 pytest.raises(Exception) with competing argument call reports",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(make_item())\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) with resolved callee having two failure exits reports",
			rule: "T626",
			files: map[string]string{
				"app.py":     "def work(x):\n    if x < 0:\n        raise ValueError('neg')\n    if x == 0:\n        raise KeyError('zero')\n    return x\n",
				"test_ef.py": "import pytest\nfrom app import work\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) single call clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single_opaque():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(ValueError) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_narrow():\n    with pytest.raises(ValueError):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception, match=...) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_match():\n    with pytest.raises(Exception, match='bad'):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception) as exc with later check clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_checked_exc():\n    with pytest.raises(Exception) as exc:\n        work(-1)\n    assert 'bad' in str(exc.value)\n",
			},
			want: false,
		},
		{
			name: "T626 bare toThrow() with competing call reports",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('broad', () => {\n  expect(() => work(makeItem())).toThrow();\n});\n",
			},
			want: true,
		},
		{
			name: "T626 bare toThrow() single call clears",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('single opaque', () => {\n  expect(() => work(-1)).toThrow();\n});\n",
			},
			want: false,
		},
		{
			name: "T626 toThrow(Error) with two calls reports",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('broad err', () => {\n  expect(() => { prep(); work(-1); }).toThrow(Error);\n});\n",
			},
			want: true,
		},
		{
			name: "T626 toThrow(/bad/) clears",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('pattern', () => {\n  expect(() => work(-1)).toThrow(/bad/);\n});\n",
			},
			want: false,
		},
		{
			name: "T626 rust #[should_panic] with competing call reports",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic]\nfn broad() { prep(); work(-1); }\n",
			},
			want: true,
		},
		{
			name: "T626 rust #[should_panic] single call clears",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic]\nfn single_opaque() { work(-1); }\n",
			},
			want: false,
		},
		{
			name: "T626 rust #[should_panic(expected = ...)] clears",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic(expected = \"bad\")]\nfn narrow() { work(-1); }\n",
			},
			want: false,
		},
		{
			name: "T627 raises block with parse then subject reports",
			rule: "T627",
			files: map[string]string{
				"helpers.py": "def parse_cfg(x):\n    if not x:\n        raise ValueError('bad')\n    return x\ndef work(cfg):\n    if cfg == 'x':\n        raise ValueError('bad')\n",
				"test_ef.py": "import pytest\nfrom helpers import parse_cfg, work\n\ndef test_multi():\n    with pytest.raises(ValueError):\n        cfg = parse_cfg('x')\n        work(cfg)\n",
			},
			want: true,
		},
		{
			name: "T627 raises block with single call clears",
			rule: "T627",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single():\n    cfg = parse_cfg('x')\n    with pytest.raises(ValueError):\n        work(cfg)\n",
			},
			want: false,
		},
		{
			name: "T628 try/catch checks only in catch reports",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('catch only', () => {\n  try {\n    parse('{');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: true,
		},
		{
			name: "T628 try/catch with expect.assertions(1) clears",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('counted', () => {\n  expect.assertions(1);\n  try {\n    parse('{');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: false,
		},
		{
			name: "T628 try/catch with throw after guarded call clears",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('fail after', () => {\n  try {\n    parse('{');\n    throw new Error('expected failure');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, body := range tc.files {
				if tc.rule != "T628" && len(tc.files) == 1 {
					tc.files[name] = body + map[string]string{".py": failingPy, ".ts": failingTS, ".rs": failingRS}[path.Ext(name)]
				}
			}
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}

// TestWildcardAndBlockExpectedFailureLimitationProbes retains executable probes
// and paired controls for surfaces where wildcard-to-interaction argument binding
// (wildcard_interactions) or multi-statement block expected-failure regions
// (block_expected_failure) are not yet lowered. Each case verifies exact test
// discovery and the specific missing relation or region variant so a lost or
// unparsed test cannot pass silently.
func TestWildcardAndBlockExpectedFailureLimitationProbes(t *testing.T) {
	assertDiscovered := func(t *testing.T, files map[string]string, rule string) {
		t.Helper()
		r := lossScan(t, nil, files)
		if r.Run.Tests != 1 {
			t.Fatalf("expected 1 discovered test, got %d (warnings=%v)", r.Run.Tests, r.Run.Warnings)
		}
		if hasRule(r, rule) {
			t.Fatalf("expected %s not to fire while limitation holds; if lowering was added, move this pair into rules/origins.yaml and update construct conformance", rule)
		}
	}

	wildcardProbes := []struct {
		name    string
		path    string
		probe   string
		control string
	}{
		{
			name:    "T610 cs Moq Verify lambda matcher unmodeled",
			path:    "WildTests.cs",
			probe:   "using Moq;\nusing Xunit;\npublic class WildTests {\n  [Fact] public void Any() {\n    var store = new Mock<IStore>();\n    store.Object.Put(\"a\", 1);\n    store.Verify(s => s.Put(It.IsAny<string>(), It.IsAny<int>()));\n  }\n}\n",
			control: "using Moq;\nusing Xunit;\npublic class WildTests {\n  [Fact] public void Concrete() {\n    var store = new Mock<IStore>();\n    store.Object.Put(\"a\", 1);\n    store.Verify(s => s.Put(\"a\", It.IsAny<int>()));\n  }\n}\n",
		},
		{
			name:    "T610 cpp GMock EXPECT_CALL macro unmodeled",
			path:    "wild_test.cc",
			probe:   "#include <gmock/gmock.h>\n#include <gtest/gtest.h>\nTEST(WildSuite, Any) {\n  MockStore store;\n  EXPECT_CALL(store, put(testing::_, testing::_));\n}\n",
			control: "#include <gmock/gmock.h>\n#include <gtest/gtest.h>\nTEST(WildSuite, Concrete) {\n  MockStore store;\n  EXPECT_CALL(store, put(\"a\", testing::_));\n}\n",
		},
	}
	for _, tc := range wildcardProbes {
		t.Run(tc.name, func(t *testing.T) {
			test := lowerSingleTest(t, tc.path, tc.probe)
			for _, c := range test.Checks {
				if c.Kind != "interaction" {
					continue
				}
				for _, op := range c.Operands {
					if op != nil && op.Wildcard {
						t.Fatalf("wildcard operand is now bound to interaction check on %s; promote to rules/origins.yaml", tc.path)
					}
				}
			}
			assertDiscovered(t, map[string]string{tc.path: tc.probe}, "T610")
			assertDiscovered(t, map[string]string{tc.path: tc.control}, "T610")
		})
	}

	blockProbes := []struct {
		name        string
		path        string
		wantVariant string
		probe       string
		control     string
	}{
		{
			name:        "T627 js expect-toThrow callback lowers as closure region",
			path:        "ef.test.js",
			wantVariant: "closure",
			probe:       "test('multi', () => {\n  expect(() => {\n    const cfg = parseCfg('x');\n    work(cfg);\n  }).toThrow(Error);\n});\n",
			control:     "test('single', () => {\n  const cfg = parseCfg('x');\n  expect(() => work(cfg)).toThrow(RangeError);\n});\n",
		},
		{
			name:        "T627 ts expect-toThrow callback lowers as closure region",
			path:        "ef.test.ts",
			wantVariant: "closure",
			probe:       "test('multi', () => {\n  expect(() => {\n    const cfg = parseCfg('x');\n    work(cfg);\n  }).toThrow(Error);\n});\n",
			control:     "test('single', () => {\n  const cfg = parseCfg('x');\n  expect(() => work(cfg)).toThrow(RangeError);\n});\n",
		},
		{
			name:        "T627 tsx expect-toThrow callback lowers as closure region",
			path:        "ef.test.tsx",
			wantVariant: "closure",
			probe:       "test('multi', () => {\n  expect(() => {\n    const cfg = parseCfg('x');\n    work(cfg);\n  }).toThrow(Error);\n});\n",
			control:     "test('single', () => {\n  const cfg = parseCfg('x');\n  expect(() => work(cfg)).toThrow(RangeError);\n});\n",
		},
		{
			name:        "T627 rs should_panic lowers as attribute region",
			path:        "ef_test.rs",
			wantVariant: "attribute",
			probe:       "fn parse_cfg(x: &str) -> i32 { panic!(\"cfg\") }\nfn work(x: i32) { panic!(\"work\") }\n#[test]\n#[should_panic(expected = \"work\")]\nfn multi() {\n    let cfg = parse_cfg(\"x\");\n    work(cfg);\n}\n",
			control:     "fn work(x: i32) { panic!(\"work\") }\n#[test]\n#[should_panic(expected = \"work\")]\nfn single() {\n    work(1);\n}\n",
		},
	}
	for _, tc := range blockProbes {
		t.Run(tc.name, func(t *testing.T) {
			test := lowerSingleTest(t, tc.path, tc.probe)
			sawExpectedVariant := false
			for _, reg := range test.Regions {
				if reg.Kind == "expected_failure" {
					if reg.Variant == "block" {
						t.Fatalf("expected_failure region now lowers as block on %s; promote to rules/origins.yaml", tc.path)
					}
					if reg.Variant == tc.wantVariant {
						sawExpectedVariant = true
					}
				}
			}
			if !sawExpectedVariant {
				t.Fatalf("expected an expected_failure region with variant %q in %s, got %+v", tc.wantVariant, tc.path, test.Regions)
			}
			assertDiscovered(t, map[string]string{tc.path: tc.probe}, "T627")
			assertDiscovered(t, map[string]string{tc.path: tc.control}, "T627")
		})
	}
}

// TestRubyPHPInteractionProjectionAndChainOrder verifies:
// (a) mixed concrete + wildcard interaction calls bind wildcards cleanly while
//
//	clearing T610 and preserving independent metadata dependencies;
//
// (b) non-interaction matcher chains preserve inner-to-outer argument order.
func TestRubyPHPInteractionProjectionAndChainOrder(t *testing.T) {
	t.Run("ruby mixed wildcard preserves metadata dependency", func(t *testing.T) {
		src := "RSpec.describe 'wild' do\n  it 'mixed' do\n    store = spy('store')\n    store.put('a', 1)\n    expect(store).to have_received(:put).with('a', anything).exactly(compute_count()).times\n  end\nend\n"
		test := lowerSingleTest(t, "wild_spec.rb", src)
		foundWild, foundConcrete := false, false
		for _, c := range test.Checks {
			if c.Kind == "interaction" {
				for _, op := range c.Operands[1:] {
					if op.Wildcard {
						foundWild = true
					} else {
						foundConcrete = true
					}
				}
			}
		}
		if !foundWild || !foundConcrete {
			t.Fatalf("expected mixed wildcard + concrete operands in Ruby interaction check, got %+v", test.Checks)
		}
		foundMeta := false
		for _, op := range test.Operations {
			if op.Name == "compute_count" {
				foundMeta = true
			}
		}
		if !foundMeta {
			t.Fatalf("expected metadata dependency compute_count to remain in test.Operations, got %+v", test.Operations)
		}
	})

	t.Run("php mixed wildcard preserves metadata dependency", func(t *testing.T) {
		src := "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass WildTest extends TestCase {\n  public function testMixed(): void {\n    $store = $this->createMock(Store::class);\n    $store->expects($this->exactly(computeCount()))->method('put')->with('a', $this->anything());\n  }\n}\n"
		test := lowerSingleTest(t, "WildTest.php", src)
		foundWild, foundConcrete := false, false
		for _, c := range test.Checks {
			if c.Kind == "interaction" {
				for _, op := range c.Operands[1:] {
					if op.Wildcard {
						foundWild = true
					} else {
						foundConcrete = true
					}
				}
			}
		}
		if !foundWild || !foundConcrete {
			t.Fatalf("expected mixed wildcard + concrete operands in PHP interaction check, got %+v", test.Checks)
		}
		foundMeta := false
		for _, op := range test.Operations {
			if op.Name == "computeCount" {
				foundMeta = true
			}
		}
		if !foundMeta {
			t.Fatalf("expected metadata dependency computeCount to remain in test.Operations, got %+v", test.Operations)
		}
	})

	t.Run("ruby non-interaction chain preserves argument order", func(t *testing.T) {
		src := "RSpec.describe 'chain' do\n  it 'order' do\n    expect(val).to be_within(0.1).of(1.0)\n  end\nend\n"
		test := lowerSingleTest(t, "chain_spec.rb", src)
		if len(test.Checks) != 1 || len(test.Checks[0].Operands) < 3 {
			t.Fatalf("expected 1 allclose check with 3 operands, got %+v", test.Checks)
		}
		// be_within(0.1).of(1.0) lowers to allclose(actual=val, expected=1.0, tolerance=0.1).
		if test.Checks[0].Kind != "allclose" || test.Checks[0].Operands[1].Raw != "1.0" || test.Checks[0].Operands[2].Raw != "0.1" {
			t.Fatalf("expected be_within(0.1).of(1.0) -> allclose(val, 1.0, 0.1), got kind=%q operands=%+v", test.Checks[0].Kind, test.Checks[0].Operands)
		}
	})
}

// TestKotlinSwiftInertDiscardedVsConsumedControls verifies that bare discarded
// comparisons in Kotlin/Swift test bodies emit T408 while trailing comparisons
// consumed as implicit returns or predicates in lambdas/closures do not.
func TestKotlinSwiftInertDiscardedVsConsumedControls(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "kotlin bare discarded comparison triggers T408",
			files: map[string]string{
				"src/main/kotlin/Calc.kt":      "package shop\nobject Calc {\n  fun compute(x: Int): Int { return x + 1 }\n}\n",
				"src/test/kotlin/InertTest.kt": "package shop\nimport org.junit.jupiter.api.Test\nclass InertTest {\n  @Test fun bare() {\n    Calc.compute(0) == 1\n  }\n}\n",
			},
			want: true,
		},
		{
			name: "kotlin bare discarded less-than comparison triggers T408",
			files: map[string]string{
				"src/main/kotlin/Calc.kt":      "package shop\nobject Calc {\n  fun compute(x: Int): Int { return x + 1 }\n}\n",
				"src/test/kotlin/InertTest.kt": "package shop\nimport kotlin.test.Test\nclass InertTest {\n  @Test fun bareLt() {\n    val x = Calc.compute(1)\n    x < 2\n  }\n}\n",
			},
			want: true,
		},
		{
			name: "kotlin generic method call with type argument is not an inert comparison",
			files: map[string]string{
				"InertTest.kt": "import kotlin.test.Test\nclass InertTest {\n  @Test fun genericLookup() {\n    registry.lookup<Item.Token>(tag(\"primary\"))\n  }\n}\n",
			},
			want: false,
		},
		{
			name: "kotlin generic top-level call with type argument is not an inert comparison",
			files: map[string]string{
				"InertTest.kt": "import kotlin.test.Test\nclass InertTest {\n  @Test fun genericVerify() {\n    verifyType<Entry>(candidate)\n  }\n}\n",
			},
			want: false,
		},
		{
			name: "kotlin trailing comparison in lambda predicate is consumed, not inert",
			files: map[string]string{
				"InertTest.kt": "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertTrue\nclass InertTest {\n  @Test fun lambdaPred() {\n    val items = listOf(1, 2)\n    assertTrue(items.any { it == 1 })\n  }\n}\n",
			},
			want: false,
		},
		{
			name: "swift bare discarded comparison triggers T408",
			files: map[string]string{
				"Sources/Shop/Calc.swift":          "public enum Calc {\n  public static func compute() -> Int { return 1 }\n}\n",
				"Tests/ShopTests/InertTests.swift": "import Testing\n@testable import Shop\n@Test func bare() {\n  Calc.compute() == 1\n}\n",
			},
			want: true,
		},
		{
			name: "swift trailing comparison in closure predicate is consumed, not inert",
			files: map[string]string{
				"InertTests.swift": "import Testing\n@Test func closurePred() {\n  let items = [1, 2]\n  #expect(items.contains { $0 == 1 })\n}\n",
			},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if r.Run.Tests != 1 {
				t.Fatalf("expected 1 discovered test, got %d", r.Run.Tests)
			}
			if got := hasRule(r, "T408"); got != tc.want {
				t.Fatalf("hasRule(T408) = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestKotlinCollectionFactoryLimitationProbe retains an executable probe for
// Kotlin where runtime collections use factory calls (listOf/intArrayOf/arrayOf)
// that parse as call expressions rather than collection literals.
func TestKotlinCollectionFactoryLimitationProbe(t *testing.T) {
	probe := "import kotlin.test.*\nclass MemTest {\n  @Test fun fixture() {\n    val xs = listOf(1, 2)\n    assertTrue(xs.contains(1))\n  }\n}\n"
	test := lowerSingleTest(t, "MemTest.kt", probe)
	var found *graph.Check
	for _, c := range test.Checks {
		if c.Kind == "contains" && len(c.Operands) >= 2 {
			found = c
			break
		}
	}
	if found == nil {
		t.Fatalf("expected lowered contains check in Kotlin probe, got %+v", test.Checks)
	}
	if found.Operands[0].Kind == "collection" {
		t.Fatalf("Kotlin listOf now lowers as collection; promote to rules/slices.yaml and rules/circular.yaml")
	}
	if found.Operands[0].Kind != "call" {
		t.Fatalf("expected Kotlin listOf subject to lower as call, got %q", found.Operands[0].Kind)
	}
}

// TestIndexWritePlainContainerVsUnprovenReceiverAndDynamicKeyControls verifies
// that indexed-container stores preserve escaping/unknown effects whenever the
// receiver is not a positively identified plain mapping literal (e.g. arbitrary
// receivers that may overload []= / __setitem__, or JS objects with setters) or
// the index key is dynamic. (The supported Ruby plain-hash match and read-back
// control live in rules/origins.yaml T613.)
func TestIndexWritePlainContainerVsUnprovenReceiverAndDynamicKeyControls(t *testing.T) {
	cases := []struct {
		name     string
		testPath string
		files    map[string]string
	}{
		{
			name:     "arbitrary unresolved receiver (possible overloaded []=) keeps escaping effect",
			testPath: "write_spec.rb",
			files: map[string]string{
				"lib.rb":        "def enable(obj)\n  obj[:active] = true\n  true\nend\n",
				"write_spec.rb": "require_relative 'lib'\nRSpec.describe 'w' do\n  it 'custom' do\n    obj = make_box()\n    expect(enable(obj)).to eq(true)\n  end\nend\n",
			},
		},
		{
			name:     "dynamic key on plain hash literal keeps escaping effect",
			testPath: "write_spec.rb",
			files: map[string]string{
				"lib.rb":        "def enable(obj, key)\n  obj[key] = true\n  true\nend\n",
				"write_spec.rb": "require_relative 'lib'\nRSpec.describe 'w' do\n  it 'dynamic' do\n    obj = {}\n    expect(enable(obj, :active)).to eq(true)\n  end\nend\n",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tracked := make(map[string]bool, len(tc.files))
			for p := range tc.files {
				tracked[p] = true
			}
			idx := index.New(tracked, frameworks.Builtin())
			for p, src := range tc.files {
				if err := idx.Add(p, []byte(src)); err != nil {
					t.Fatalf("idx.Add(%s): %v", p, err)
				}
			}
			tests := idx.Open().Tests(tc.testPath)
			if len(tests) != 1 {
				t.Fatalf("expected 1 lowered test, got %d", len(tests))
			}
			foundEscaping := false
			for _, op := range tests[0].Operations {
				if op.Name != "enable" {
					continue
				}
				if op.Summary != nil && op.Summary.Complete {
					t.Fatalf("expected incomplete summary for %s, got Complete=true", tc.name)
				}
				for _, eff := range op.Effects {
					if eff.Kind == "write" && eff.Escapes {
						foundEscaping = true
					}
				}
			}
			if !foundEscaping {
				t.Fatalf("expected an escaping write effect on enable() for %s", tc.name)
			}
			r := lossScan(t, nil, tc.files)
			if r.Run.Tests != 1 || hasRule(r, "T613") {
				t.Fatalf("Tests=%d hasRule(T613)=%v, want 1 and false", r.Run.Tests, hasRule(r, "T613"))
			}
		})
	}
}

// A broad expectation proves nothing about a call thinmint cannot follow, so
// the answer is unknown and is counted. It is clear only when the competing
// call cannot fail.
func TestCompetingFailureNeedsAKnownFailure(t *testing.T) {
	only := *bundledPlanForTests(t)
	only.Rules = slices.DeleteFunc(slices.Clone(only.Rules), func(r query.Rule) bool { return r.ID != "T626" })
	fixtures := map[string]struct{ test, failing, total string }{
		"py": {"import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(prep())\n", failingPy, "\ndef prep():\n    return 1\n\ndef work(x):\n    if x < 0:\n        raise ValueError('work')\n    return x\n"},
		"js": {"test('broad', () => {\n  expect(() => work(prep())).toThrow();\n});\n", failingTS, "\nfunction prep() { return 1; }\nfunction work(x) { if (x < 0) { throw new Error('work'); } return x; }\n"},
		"rs": {"#[test]\n#[should_panic]\nfn broad() { work(prep()); }\n", failingRS, "\nfn prep() -> i32 { 1 }\nfn work(x: i32) -> i32 { if x < 0 { panic!(\"work\"); } x }\n"},
	}
	fixtures["ts"], fixtures["tsx"] = fixtures["js"], fixtures["js"]
	names := map[string]string{"py": "test_ef.py", "js": "ef.test.js", "ts": "ef.test.ts", "tsx": "ef.test.tsx", "rs": "lib.rs"}
	for surface, f := range fixtures {
		for _, tc := range []struct {
			name, definitions string
			findings          int
			unknown           bool
		}{
			{"known failure", f.failing, 1, false},
			{"cannot fail", f.total, 0, false},
			{"unresolved", "", 0, true},
		} {
			t.Run(surface+" "+tc.name, func(t *testing.T) {
				initFactTestRepo(t, map[string]string{names[surface]: f.test + tc.definitions})
				r, err := engine.Scan(&only, engine.Options{Severity: "low"})
				if err != nil {
					t.Fatal(err)
				}
				found := 0
				for _, g := range r.Groups {
					found += len(g.Findings)
				}
				if found != tc.findings || (r.Run.Unknown > 0) != tc.unknown {
					t.Errorf("%d findings and %d unknown, want %d and unknown %t", found, r.Run.Unknown, tc.findings, tc.unknown)
				}
			})
		}
	}
}
