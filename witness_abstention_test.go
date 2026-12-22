package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// witnessCase names one test of an inert fixture. Alternative is the value
// that replay may show, and withheld is a reason that must be reported when it
// shows none. With neither, the declaration is already unknown.
type witnessCase struct {
	test, alternative, withheld string
}

const (
	inDropped = "syntax that is not modeled"
	inShared  = "code outside this subtest"
	inStorage = "a helper that reads shared storage"
	inBranch  = "a branch condition"
	inFailing = "an operation on the result that could fail"
)

type witnessSurface struct {
	name, path string
	files      map[string]string
	cases      []witnessCase
}

func webWitnessSurface(ext string) witnessSurface {
	path := "web_" + ext + "/shape.test." + ext
	return witnessSurface{name: ext, path: path, files: map[string]string{
		"web_" + ext + "/prod." + ext: "export function compute(x) { return \"ok\"; }\nexport function count(x) { return 3; }\n",
		path: `import { compute, count } from "./prod";
test("invoked function", () => { const r = compute(1); expect(typeof r).toBe("string"); (() => { expect(r).toBe("ok"); })(); });
test("invoked alias", () => { const r = compute(1); expect(typeof r).toBe("string"); const s = r; (() => { expect(s).toBe("ok"); })(); });
test("invoked element", () => { const r = compute(1); expect(typeof r).toBe("string"); const box = { v: r }; (() => { expect(box.v).toBe("ok"); })(); });
test("own parameter", () => { const r = compute(1); expect(typeof r).toBe("string"); ((r) => { expect(r).toBe("x"); })("x"); });
test("own local", () => { const r = compute(1); expect(typeof r).toBe("string"); (() => { const r = "x"; expect(r).toBe("x"); })(); });
test("own member", () => { const r = compute(1); const box = { r: "x" }; expect(typeof r).toBe("string"); (() => { expect(box.r).toBe("x"); })(); });
test("wrapper class", () => { const r = compute(1); expect(r).toBeInstanceOf(String); });
test("number type", () => { const n = count(1); expect(typeof n).toBe("number"); });
test("unresolved", () => { const r = compute(1); expect(typeof r).toBe("string"); verifyElsewhere(r); });
`,
	}, cases: []witnessCase{
		{"invoked function", "", inDropped},
		{"invoked alias", "", inDropped},
		{"invoked element", "", inDropped},
		{"own parameter", "text:", ""},
		{"own local", "text:", ""},
		{"own member", "text:", ""},
		{"wrapper class", "", ""},
		{"number type", "number:0", ""},
		{"unresolved", "", ""},
	}}
}

func witnessSurfaces() []witnessSurface {
	return []witnessSurface{
		webWitnessSurface("js"), webWitnessSurface("ts"), webWitnessSurface("tsx"),
		{name: "py", path: "py/test_shape.py", files: map[string]string{
			"py/prod.py": "def compute(x):\n    return \"ok\"\n\ndef ratio(x):\n    return x / 2\n\ndef flag(x):\n    return unknown(x)\n",
			"py/test_shape.py": `from prod import compute, ratio, flag

SEEN = None
OTHER = None

class Box:
    pass

def test_match():
    r = compute(1)
    assert isinstance(r, str)
    match r:
        case "ok":
            pass
        case _:
            raise AssertionError(r)

def test_match_alias():
    r = compute(1)
    s = r
    assert isinstance(r, str)
    match s:
        case "ok":
            pass
        case _:
            raise AssertionError(s)

def test_match_unpacked():
    r = compute(1)
    s, n = r, 1
    assert isinstance(r, str)
    match s:
        case "ok":
            pass
        case _:
            raise AssertionError(s)

def test_match_other():
    r = compute(1)
    n = 1
    assert isinstance(r, str)
    match n:
        case 1:
            pass
        case _:
            raise AssertionError(n)

def test_match_member():
    r = compute(1)
    n = Box
    assert isinstance(r, str)
    match n.r:
        case 1:
            pass
        case _:
            raise AssertionError(n)

def test_nested_parameter():
    r = compute(1)
    assert isinstance(r, str)
    def verify(r):
        match r:
            case 1:
                pass
            case _:
                raise AssertionError(r)
    count = 1

def check_match(value):
    match value:
        case "ok":
            pass
        case _:
            raise AssertionError(value)

def test_helper_match():
    r = compute(1)
    assert isinstance(r, str)
    check_match(r)

def test_helper_match_other():
    r = compute(1)
    assert isinstance(r, str)
    check_match("ok")

def check_seen():
    assert SEEN == "ok"

def test_helper_global():
    global SEEN
    SEEN = compute(1)
    assert isinstance(SEEN, str)
    check_seen()

def test_helper_other_global():
    global OTHER
    OTHER = compute(1)
    assert isinstance(OTHER, str)
    check_seen()

def test_two_branches():
    r = compute(1)
    n = flag(1)
    assert isinstance(r, str)
    if n == 3:
        print(n)
    if r == "ok":
        print(n)

def test_subscript():
    r = compute(1)
    assert isinstance(r, str)
    first = r[0]

def test_message():
    r = compute(1)
    assert isinstance(r, str), f"got {r!r}"

def test_float():
    r = ratio(1)
    assert isinstance(r, float)

def test_float_present():
    r = ratio(1)
    assert r is not None
    assert isinstance(r, float)

def test_int():
    r = flag(1)
    assert isinstance(r, int)

def test_int_not_float():
    r = flag(1)
    assert isinstance(r, int)
    assert not isinstance(r, float)

def test_int_and_float():
    r = flag(1)
    assert isinstance(r, int)
    assert isinstance(r, float)

def test_bool_not_int():
    r = flag(1)
    assert isinstance(r, bool)
    assert not isinstance(r, int)

def test_bool_not_float():
    r = flag(1)
    assert isinstance(r, bool)
    assert not isinstance(r, float)

def test_unresolved():
    r = compute(1)
    assert isinstance(r, str)
    verify_elsewhere(r)
`}, cases: []witnessCase{
			{"test_match", "", inDropped},
			{"test_match_alias", "", inDropped},
			{"test_match_unpacked", "", inDropped},
			{"test_match_other", "text:", ""},
			{"test_match_member", "text:", ""},
			{"test_nested_parameter", "text:", ""},
			{"test_helper_match", "", inDropped},
			{"test_helper_match_other", "text:", ""},
			{"test_helper_global", "", inStorage},
			{"test_helper_other_global", "text:", ""},
			{"test_two_branches", "", inBranch},
			{"test_subscript", "", inFailing},
			{"test_message", "text:", ""},
			{"test_float", "float:0.5", ""},
			{"test_float_present", "float:0.5", ""},
			{"test_int", "number:0", ""},
			{"test_int_not_float", "number:0", ""},
			{"test_int_and_float", "", ""},
			{"test_bool_not_int", "", ""},
			{"test_bool_not_float", "bool:false", ""},
			{"test_unresolved", "", ""},
		}},
		{name: "go", path: "goshape/shape_test.go", files: map[string]string{
			"goshape/prod.go": "package goshape\n\nfunc compute(x int) string { return \"ok\" }\nfunc items(x int) []string { return []string{\"a\", \"b\"} }\n",
			"goshape/shape_test.go": `package goshape

import "testing"

type box struct{ r string }

func TestInvoked(t *testing.T) {
	r := compute(1)
	if len(r) != 2 {
		t.Fatalf("got %v", r)
	}
	func() {
		if r != "ok" {
			t.Fatal("bad")
		}
	}()
}
func TestInvokedElement(t *testing.T) {
	r := compute(1)
	all := []string{r}
	if len(r) != 2 {
		t.Fatal("bad")
	}
	func() {
		if all[0] != "ok" {
			t.Fatal("bad")
		}
	}()
}
func TestInvokedShadow(t *testing.T) {
	r := compute(1)
	if len(r) != 2 {
		t.Fatalf("got %v", r)
	}
	func() {
		r := "x"
		if r != "x" {
			t.Fatal("bad")
		}
	}()
}
func TestInvokedMember(t *testing.T) {
	r := compute(1)
	b := box{"x"}
	if len(r) != 2 {
		t.Fatalf("got %v", r)
	}
	func() {
		if b.r != "x" {
			t.Fatal("bad")
		}
	}()
}
func TestSub(t *testing.T) {
	r := compute(1)
	if len(r) != 2 {
		t.Fatal("bad")
	}
	t.Run("strong", func(t *testing.T) {
		if r != "ok" {
			t.Fatal("bad")
		}
	})
}
func TestParent(t *testing.T) {
	r := compute(1)
	if r != "ok" {
		t.Fatal("bad")
	}
	t.Run("weak", func(t *testing.T) {
		if len(r) != 2 {
			t.Fatal("bad")
		}
	})
}
func TestOwn(t *testing.T) {
	t.Run("strong", func(t *testing.T) {
		r := compute(1)
		if r != "ok" {
			t.Fatal("bad")
		}
	})
	t.Run("weak", func(t *testing.T) {
		r := compute(1)
		if len(r) != 2 {
			t.Fatal("bad")
		}
	})
}
func TestIndex(t *testing.T) {
	r := items(1)
	if r == nil {
		t.Fatal("bad")
	}
	_ = r[1]
}
func TestUnresolved(t *testing.T) {
	r := compute(1)
	if len(r) != 2 {
		t.Fatal("bad")
	}
	verifyElsewhere(t, r)
}
`}, cases: []witnessCase{
			{"TestInvoked", "", inDropped},
			{"TestInvokedElement", "", inDropped},
			{"TestInvokedShadow", "text:aa", ""},
			{"TestInvokedMember", "text:aa", ""},
			{"TestSub", "", inDropped},
			{"TestParent/weak", "", inShared},
			{"TestOwn/weak", "text:aa", ""},
			{"TestIndex", "", inFailing},
			{"TestUnresolved", "", ""},
		}},
		{name: "kt", path: "kt/src/test/kotlin/ShapeTest.kt", files: map[string]string{
			"kt/src/main/kotlin/Calc.kt": "package shop\nobject Calc { fun compute(x: Int): String { return \"ok\" } }\n",
			"kt/src/test/kotlin/ShapeTest.kt": `package shop
import kotlin.test.*
class ShapeTest {
  @Test fun template() { val r = Calc.compute(1); assertNotNull(r); assertEquals("ok!", "$r!") }
  @Test fun rawTemplate() { val r = Calc.compute(1); assertNotNull(r); assertEquals("ok", """$r""") }
  @Test fun escaped() { val r = Calc.compute(1); assertNotNull(r); assertEquals("\$r!", "\$r!") }
  @Test fun otherTemplate() { val r = Calc.compute(1); val s = "x"; assertNotNull(r); assertEquals("x!", "$s!") }
  @Test fun unresolved() { val r = Calc.compute(1); assertNotNull(r); verifyElsewhere(r) }
}
`}, cases: []witnessCase{
			{"ShapeTest.template", "", inDropped},
			{"ShapeTest.rawTemplate", "", ""},
			{"ShapeTest.escaped", "text:", ""},
			{"ShapeTest.otherTemplate", "text:", ""},
			{"ShapeTest.unresolved", "", ""},
		}},
		{name: "swift", path: "swift/Tests/ShopTests/ShapeTests.swift", files: map[string]string{
			"swift/Sources/Shop/Calc.swift": "enum Calc { static func compute(_ x: Int) -> String { return \"ok\" } }\n",
			"swift/Tests/ShopTests/ShapeTests.swift": `import XCTest
@testable import Shop
final class ShapeTests: XCTestCase {
  func testRaw() { let r = Calc.compute(1); XCTAssertNotNil(r); XCTAssertEqual(#"\#(r)"#, "ok") }
  func testRawText() { let r = Calc.compute(1); XCTAssertNotNil(r); XCTAssertEqual(#"\(r)"#, #"\(r)"#) }
  func testUnresolved() { let r = Calc.compute(1); XCTAssertNotNil(r); verifyElsewhere(r) }
}
`}, cases: []witnessCase{
			{"ShapeTests.testRaw", "", inDropped},
			{"ShapeTests.testRawText", "text:", ""},
			{"ShapeTests.testUnresolved", "", ""},
		}},
		{name: "rb", path: "rb/spec/shape_spec.rb", files: map[string]string{
			"rb/lib/calc.rb": "def compute(x)\n  \"ok\"\nend\n",
			"rb/spec/shape_spec.rb": `require_relative "../lib/calc"
RSpec.describe "shape" do
  it("shovels") { r = compute(1); o = []; expect(r).to be_a(String); o << r; expect(o).to eq(["ok"]) }
  it("shovels other") { r = compute(1); o = []; s = "x"; expect(r).to be_a(String); o << s; expect(s).to eq("x") }
  it("unresolved") { r = compute(1); expect(r).to be_a(String); verify_elsewhere(r) }
end
`}, cases: []witnessCase{
			{"shovels", "", inDropped},
			{"shovels other", "text:", ""},
			{"unresolved", "", ""},
		}},
		{name: "php", path: "php/tests/ShapeTest.php", files: map[string]string{
			"php/src/Calc.php": "<?php\nfunction compute($x) { return \"ok\"; }\nclass Calc { public static function raw(int $x) { return $x / 2; } }\n",
			"php/tests/ShapeTest.php": `<?php
use PHPUnit\Framework\TestCase;
class ShapeTest extends TestCase {
  public function testFloat() { $r = Calc::raw(1); $this->assertIsFloat($r); }
  public function testInt() { $r = Calc::raw(1); $this->assertIsInt($r); }
  public function testIntAndFloat() { $r = Calc::raw(1); $this->assertIsInt($r); $this->assertIsFloat($r); }
  public function testUnresolved() { $r = compute(1); $this->assertNotNull($r); verifyElsewhere($r); }
}
`}, cases: []witnessCase{
			{"ShapeTest::testFloat", "float:0.5", ""},
			{"ShapeTest::testInt", "number:0", ""},
			{"ShapeTest::testIntAndFloat", "", ""},
			{"ShapeTest::testUnresolved", "", ""},
		}},
		{name: "rs", path: "rs/tests/shape.rs", files: map[string]string{
			"rs/tests/shape.rs": `fn compute(x: i32) -> &'static str { "ok" }
#[test]
fn weak() { let r = compute(1); assert_eq!(r.len(), 2); }
#[test]
fn invoked() { let r = compute(1); assert_eq!(r.len(), 2); (|| assert_eq!(r, "ok"))(); }
#[test]
fn unresolved() { let r = compute(1); assert_eq!(r.len(), 2); verify_elsewhere(r); }
`}, cases: []witnessCase{
			{"weak", "text:aa", ""},
			{"invoked", "", "any"},
			{"unresolved", "", ""},
		}},
		{name: "java", path: "java/src/test/java/ShapeTest.java", files: map[string]string{
			"java/src/main/java/Calc.java": "class Calc { static String compute(int x) { return \"ok\"; } }\n",
			"java/src/test/java/ShapeTest.java": `import static org.junit.jupiter.api.Assertions.*;
import org.junit.jupiter.api.Test;
class ShapeTest {
  @Test void weak() { String r = Calc.compute(1); assertNotNull(r); }
  @Test void unary() { String r = Calc.compute(1); assertNotNull(r); Runnable v = () -> assertEquals("ok", r); v.run(); }
  @Test void unresolved() { String r = Calc.compute(1); assertNotNull(r); verifyElsewhere(r); }
}
`}, cases: []witnessCase{
			{"ShapeTest.weak", "text:", ""},
			{"ShapeTest.unary", "", "any"},
			{"ShapeTest.unresolved", "", ""},
		}},
		{name: "cs", path: "cs/ShapeTests.cs", files: map[string]string{
			"cs/Calc.cs": "public static class Calc { public static string Compute(int x) { return \"ok\"; } }\n",
			"cs/ShapeTests.cs": `using Xunit;
public class ShapeTests {
  [Fact] public void Weak() { var r = Calc.Compute(1); Assert.NotNull(r); }
  [Fact] public void Invoked() { var r = Calc.Compute(1); Assert.NotNull(r); System.Action v = () => Assert.Equal("ok", r); v(); }
  [Fact] public void Unresolved() { var r = Calc.Compute(1); Assert.NotNull(r); VerifyElsewhere(r); }
}
`}, cases: []witnessCase{
			{"ShapeTests.Weak", "text:", ""},
			{"ShapeTests.Invoked", "", "any"},
			{"ShapeTests.Unresolved", "", ""},
		}},
		{name: "cpp", path: "cpp/shape_test.cc", files: map[string]string{
			"cpp/calc.h": "#pragma once\n#include <string>\ninline std::string compute(int x) { return \"ok\"; }\n",
			"cpp/shape_test.cc": `#include <gtest/gtest.h>
#include "calc.h"
TEST(Shape, Weak) { std::string r = compute(1); EXPECT_EQ(r.size(), 2); }
TEST(Shape, Invoked) { std::string r = compute(1); EXPECT_EQ(r.size(), 2); [&] { EXPECT_EQ(r, "ok"); }(); }
TEST(Shape, Unresolved) { std::string r = compute(1); EXPECT_EQ(r.size(), 2); verifyElsewhere(r); }
`}, cases: []witnessCase{
			{"Shape.Weak", "text:aa", ""},
			{"Shape.Invoked", "", "any"},
			{"Shape.Unresolved", "", ""},
		}},
	}
}

func TestWitnessNeedsEveryUseEvaluated(t *testing.T) {
	surfaces := witnessSurfaces()
	files := map[string]string{}
	for _, s := range surfaces {
		for path, src := range s.files {
			files[path] = src
		}
	}
	report := lossScan(t, nil, files)
	shown := map[string][]string{}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T703" && f.Witness != nil {
				key := g.Declaration.Path + "\x00" + g.Test
				if !f.Witness.Validated {
					t.Errorf("%s %s: T703 shown without a validated witness", g.Declaration.Path, g.Test)
				}
				shown[key] = append(shown[key], f.Witness.ValidatedValue)
			}
		}
	}
	tests := map[string]engine.Diagnostic{}
	for _, d := range report.Diagnostics {
		tests[d.Declaration.Path+"\x00"+d.Test] = d
	}
	for _, s := range surfaces {
		for _, tc := range s.cases {
			t.Run(s.name+"/"+tc.test, func(t *testing.T) {
				key := s.path + "\x00" + tc.test
				d, ok := tests[key]
				if !ok {
					t.Fatal("declaration was not discovered")
				}
				got := shown[key]
				if tc.alternative != "" {
					_, want, _ := strings.Cut(tc.alternative, ":")
					if len(got) == 0 || slices.ContainsFunc(got, func(v string) bool { return v != want }) {
						t.Fatalf("witness = %q, want %q; causes %+v", got, want, d.Causes)
					}
					return
				}
				if len(got) > 0 {
					t.Fatalf("witness %q was shown for a test that can reject it", got)
				}
				if tc.withheld == "" || tc.withheld == "any" {
					return
				}
				prefix := fmt.Sprintf("%s:%d: T703 withheld: ", s.path, d.Declaration.Line)
				if !slices.ContainsFunc(report.Run.Warnings, func(w string) bool {
					return strings.HasPrefix(w, prefix) && strings.Contains(w, tc.withheld)
				}) {
					t.Fatalf("no warning says the witness was withheld for %s; warnings %q", tc.withheld, report.Run.Warnings)
				}
			})
		}
	}
}
