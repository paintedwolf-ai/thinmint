package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
				"test_ef.py": "import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(make_item(), -1)\n",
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
			name: "T626 pytest.raises(Exception) single opaque call withholds",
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
				"ef.test.ts": "test('broad', () => {\n  expect(() => work(makeItem(), -1)).toThrow();\n});\n",
			},
			want: true,
		},
		{
			name: "T626 bare toThrow() single opaque call withholds",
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
			name: "T626 rust #[should_panic] single opaque call withholds",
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
				"test_ef.py": "import pytest\n\ndef test_multi():\n    with pytest.raises(ValueError):\n        cfg = parse_cfg('x')\n        work(cfg)\n",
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
		if len(test.Checks) != 1 || len(test.Checks[0].Operands) < 2 {
			t.Fatalf("expected 1 check with operands, got %+v", test.Checks)
		}
		// be_within takes actual=0, expected=1 (root arg 0.1 first, then chained .of(1.0)).
		if got := test.Checks[0].Operands[1].Raw; got != "0.1" {
			t.Fatalf("expected non-interaction chain to preserve root arg 0.1 before .of(1.0), got %q", got)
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
				"InertTest.kt": "import org.junit.jupiter.api.Test\nclass InertTest {\n  @Test fun bare() {\n    compute() == 1\n  }\n}\n",
			},
			want: true,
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
				"InertTests.swift": "import Testing\n@Test func bare() {\n  compute() == 1\n}\n",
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

// TestCollectionMembershipLimitationProbes retains executable probes for the
// two surfaces where collection_membership is explicitly unsupported:
// - Rust: contains(&x) borrows its element operand via &x (reference_expression)
// - Kotlin: listOf/intArrayOf parse as call expressions rather than collections
// Each probe verifies test discovery, check lowering, the exact missing binding
// or kind, and a paired control, while confirming general collection/membership
// support remains intact.
func TestCollectionMembershipLimitationProbes(t *testing.T) {
	t.Run("rust borrowed contains operand does not bind unborrowed element", func(t *testing.T) {
		probe := "#[test]\nfn fixture() {\n    let xs = [1, 2];\n    assert!(xs.contains(&1));\n}\n"
		control := "#[test]\nfn absent() {\n    let xs = [1, 2];\n    assert!(xs.contains(&9));\n}\n"
		test := lowerSingleTest(t, "mem_test.rs", probe)
		var found *graph.Check
		for _, c := range test.Checks {
			if c.Kind == "contains" && len(c.Operands) >= 2 {
				found = c
				break
			}
		}
		if found == nil {
			t.Fatalf("expected lowered contains check in Rust probe, got %+v", test.Checks)
		}
		if found.Operands[0].Kind != "collection" {
			t.Fatalf("expected Rust array literal subject to keep collection kind, got %q", found.Operands[0].Kind)
		}
		if found.Operands[1].Raw != "&1" {
			t.Fatalf("expected borrowed operand \"&1\", got %q (kind=%q)", found.Operands[1].Raw, found.Operands[1].Kind)
		}
		for _, item := range found.Operands[0].Args {
			if item.Kind == found.Operands[1].Kind && item.Raw == found.Operands[1].Raw {
				t.Fatalf("borrowed operand unexpectedly matched unborrowed element %+v; promote to rules/slices.yaml", item)
			}
		}
		rProbe := lossScan(t, nil, map[string]string{"mem_test.rs": probe})
		if rProbe.Run.Tests != 1 || hasRule(rProbe, "T607") {
			t.Fatalf("probe: Tests=%d T607=%v", rProbe.Run.Tests, hasRule(rProbe, "T607"))
		}
		rCtrl := lossScan(t, nil, map[string]string{"mem_test.rs": control})
		if rCtrl.Run.Tests != 1 || hasRule(rCtrl, "T607") {
			t.Fatalf("control: Tests=%d T607=%v", rCtrl.Run.Tests, hasRule(rCtrl, "T607"))
		}
	})

	t.Run("rust T661 borrowed iteration binds loop dependency to &xs rather than xs", func(t *testing.T) {
		probe := "#[test]\nfn borrowed_iter() {\n    let xs = [2, 3];\n    for item in &xs {\n        assert!(xs.contains(item));\n    }\n}\n"
		control := "#[test]\nfn borrowed_other() {\n    let xs = [2, 3];\n    let ys = [2, 3];\n    for item in &xs {\n        assert!(ys.contains(item));\n    }\n}\n"
		test := lowerSingleTest(t, "iter_test.rs", probe)
		if len(test.Loops) != 1 || test.Loops[0].Element == nil {
			t.Fatalf("expected 1 lowered loop with element, got %+v", test.Loops)
		}
		var found *graph.Check
		for _, c := range test.Checks {
			if c.Kind == "contains" && len(c.Operands) >= 2 {
				found = c
				break
			}
		}
		if found == nil {
			t.Fatalf("expected lowered contains check in Rust T661 probe, got %+v", test.Checks)
		}
		if found.Operands[1] != test.Loops[0].Element {
			t.Fatalf("expected contains operand to be the loop element directly, got %+v vs %+v", found.Operands[1], test.Loops[0].Element)
		}
		if len(test.Loops[0].Element.Deps) != 1 || test.Loops[0].Element.Deps[0].Raw != "&xs" {
			t.Fatalf("expected loop element dependency to be borrowed &xs, got %+v", test.Loops[0].Element.Deps)
		}
		if test.Loops[0].Element.Deps[0] == found.Operands[0] {
			t.Fatalf("loop element dependency now matches xs directly; promote Rust T661 to rules/circular.yaml")
		}
		rProbe := lossScan(t, nil, map[string]string{"iter_test.rs": probe})
		if rProbe.Run.Tests != 1 || hasRule(rProbe, "T661") {
			t.Fatalf("probe: Tests=%d T661=%v", rProbe.Run.Tests, hasRule(rProbe, "T661"))
		}
		rCtrl := lossScan(t, nil, map[string]string{"iter_test.rs": control})
		if rCtrl.Run.Tests != 1 || hasRule(rCtrl, "T661") {
			t.Fatalf("control: Tests=%d T661=%v", rCtrl.Run.Tests, hasRule(rCtrl, "T661"))
		}
	})

	t.Run("kotlin factory listOf lowers as call rather than collection", func(t *testing.T) {
		probe := "import kotlin.test.*\nclass MemTest {\n  @Test fun fixture() {\n    val xs = listOf(1, 2)\n    assertTrue(xs.contains(1))\n  }\n}\n"
		control := "import kotlin.test.*\nclass MemTest {\n  @Test fun absent() {\n    val xs = listOf(1, 2)\n    assertTrue(xs.contains(9))\n  }\n}\n"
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
		rProbe := lossScan(t, nil, map[string]string{"MemTest.kt": probe})
		if rProbe.Run.Tests != 1 || hasRule(rProbe, "T607") {
			t.Fatalf("probe: Tests=%d T607=%v", rProbe.Run.Tests, hasRule(rProbe, "T607"))
		}
		rCtrl := lossScan(t, nil, map[string]string{"MemTest.kt": control})
		if rCtrl.Run.Tests != 1 || hasRule(rCtrl, "T607") {
			t.Fatalf("control: Tests=%d T607=%v", rCtrl.Run.Tests, hasRule(rCtrl, "T607"))
		}
	})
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
			idx := &graph.Index{}
			tracked := make(map[string]bool, len(tc.files))
			for p, src := range tc.files {
				if err := idx.Add(p, []byte(src)); err != nil {
					t.Fatalf("idx.Add(%s): %v", p, err)
				}
				tracked[p] = true
			}
			tests := idx.Lowerer(tracked)(tc.testPath)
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
