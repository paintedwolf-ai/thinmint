package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// certaintyCase is one scan whose rule must fire or stay quiet. A quiet case
// may name the cause that keeps the claim unknown.
type certaintyCase struct {
	name, path, src string
	fires           bool
	cause           string
}

var certaintyProduction = map[string]string{
	"prod.js":                 "export function compute(x) { return x + 1; }\nexport function run(f) { return f; }\n",
	"prod.py":                 "def compute(x):\n    return x + 1\n",
	"prod.go":                 "package p\nfunc compute(x int) int { return x + 1 }\n",
	"src/main/java/Prod.java": "class Prod { int compute(int x) { return x + 1; } }\n",
	"src/main/kotlin/Prod.kt": "class Prod { fun compute(x: Int): Int { return x + 1 } }\n",
	"src/Lib.php":             "<?php\nclass Lib { public static function compute(int $x): int { return $x + 1; } }\n",
}

func hasCause(r *engine.Report, reason string) bool {
	return slices.ContainsFunc(r.Diagnostics, func(d engine.Diagnostic) bool {
		return slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == reason })
	})
}

func runCertaintyCases(t *testing.T, rule string, cases []certaintyCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{c.path: c.src}
			for path, src := range certaintyProduction {
				files[path] = src
			}
			r := lossScan(t, nil, files)
			if r.Run.Tests == 0 {
				t.Fatal("no test discovered")
			}
			if got := hasRule(r, rule); got != c.fires {
				t.Errorf("%s fired=%v, want %v; diagnostics=%+v", rule, got, c.fires, r.Diagnostics)
			}
			if c.cause != "" && !hasCause(r, c.cause) {
				t.Errorf("want cause %q; diagnostics=%+v", c.cause, r.Diagnostics)
			}
		})
	}
}

// A named nested function writes the enclosing binding just as an anonymous
// closure does, so a snapshot and a later read can differ.
func TestNestedFunctionWritesOuterBinding(t *testing.T) {
	const captured = "captured assignment"
	runCertaintyCases(t, "T406", []certaintyCase{
		{name: "js declaration", path: "a.test.js", cause: captured, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function View() { paints++; return null; }
  mount(View);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "js hoisted declaration", path: "a.test.js", cause: captured, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  mount(View);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
  function View() { paints++; return null; }
});
`},
		{name: "js declaration shadows", path: "a.test.js", fires: true, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function View() { let paints = 0; paints++; return null; }
  mount(View);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "js declaration parameter shadows", path: "a.test.js", fires: true, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function View(paints) { paints++; return null; }
  mount(View);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "js declaration never referenced", path: "a.test.js", fires: true, src: `import { tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function View() { paints++; return null; }
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "js generator declaration", path: "a.test.js", cause: captured, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function* View() { paints++; yield null; }
  mount(View);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "js object method", path: "a.test.js", cause: captured, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  mount({ render() { paints++; } });
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "tsx declaration rendered as element", path: "a.test.tsx", cause: captured, src: `import { mount, tick } from "ui";
test("settles", async () => {
  let paints = 0;
  function View() { paints++; return <p>x</p>; }
  mount(<View />);
  const before = paints;
  await tick();
  expect(paints).toBe(before);
});
`},
		{name: "py nonlocal", path: "test_a.py", cause: captured, src: `from ui import mount, tick
def test_settles():
    paints = 0
    def view():
        nonlocal paints
        paints += 1
    mount(view)
    before = paints
    tick()
    assert paints == before
`},
		{name: "py plain nonlocal assignment", path: "test_a.py", cause: captured, src: `from ui import mount, tick
def test_settles():
    paints = 0
    def view():
        nonlocal paints
        paints = paints + 1
    mount(view)
    before = paints
    tick()
    assert paints == before
`},
		{name: "py local of the same name", path: "test_a.py", fires: true, src: `from ui import mount, tick
def test_settles():
    paints = 0
    def view():
        paints = 1
        paints += 1
    mount(view)
    before = paints
    tick()
    assert paints == before
`},
		{name: "go closure", path: "a_test.go", cause: captured, src: `package p
import "testing"
func TestSettles(t *testing.T) {
	paints := 0
	view := func() { paints++ }
	mount(view)
	before := paints
	tick()
	if paints != before { t.Fatal("changed") }
}
`},
		{name: "kt local function", path: "ATest.kt", cause: captured, src: `import kotlin.test.Test
import kotlin.test.assertEquals
class ATest {
  @Test fun settles() {
    var paints = 0
    fun view() { paints++ }
    mount(::view)
    val before = paints
    tick()
    assertEquals(before, paints)
  }
}
`},
		{name: "kt local function shadows", path: "ATest.kt", fires: true, src: `import kotlin.test.Test
import kotlin.test.assertEquals
class ATest {
  @Test fun settles() {
    var paints = 0
    fun view() { var paints = 0; paints++ }
    mount(::view)
    val before = paints
    tick()
    assertEquals(before, paints)
  }
}
`},
		{name: "swift local function", path: "ATests.swift", cause: captured, src: `import XCTest
final class ATests: XCTestCase {
  func testSettles() {
    var paints = 0
    func view() { paints += 1 }
    mount(view)
    let before = paints
    tick()
    XCTAssertEqual(paints, before)
  }
}
`},
		{name: "swift local function shadows", path: "ATests.swift", fires: true, src: `import XCTest
final class ATests: XCTestCase {
  func testSettles() {
    var paints = 0
    func view() { var paints = 0; paints += 1 }
    mount(view)
    let before = paints
    tick()
    XCTAssertEqual(paints, before)
  }
}
`},
		{name: "cs local function", path: "ATest.cs", cause: captured, src: `using Xunit;
public class ATest {
  [Fact] public void Settles() {
    var paints = 0;
    void View() { paints++; }
    Ui.Mount(View);
    var before = paints;
    Ui.Tick();
    Assert.Equal(before, paints);
  }
}
`},
		{name: "cs static local function", path: "ATest.cs", fires: true, src: `using Xunit;
public class ATest {
  [Fact] public void Settles() {
    var paints = 0;
    static void View() { var paints = 0; paints++; }
    Ui.Mount(View);
    var before = paints;
    Ui.Tick();
    Assert.Equal(before, paints);
  }
}
`},
		{name: "php nested function has its own scope", path: "tests/ATest.php", fires: true, src: `<?php
use PHPUnit\Framework\TestCase;
class ATest extends TestCase {
  public function testSettles(): void {
    $paints = 0;
    function view() { $paints = 0; $paints++; }
    mount('view');
    $before = $paints;
    tick();
    $this->assertEquals($before, $paints);
  }
}
`},
		{name: "rs nested function cannot capture", path: "tests/a.rs", fires: true, src: `#[test]
fn settles() {
    let paints = 0;
    fn view() { let mut paints = 0; paints += 1; }
    mount(view);
    let before = paints;
    tick();
    assert_eq!(paints, before);
}
`},
	})
}
