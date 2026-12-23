package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// readPHP finds the tests of parsed source. The resolver does not answer for PHP
// yet, so the double says what the names mean.
func readPHP(t *testing.T, source string) []*Test {
	t.Helper()
	tree, err := syntax.Parse("tests/ATest.php", st.Surface(t, "php"), []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	d := &double{
		imports: map[string]string{"TestCase": `\PHPUnit\Framework\TestCase`, `\LogicException`: `\LogicException`},
		ambient: strings.Fields("it test todo describe beforeEach afterEach beforeAll afterAll @test @before @dataProvider @requires"),
		members: map[string]string{},
		trees:   map[string]*syntax.Tree{tree.Path(): tree},
	}
	for _, name := range strings.Fields("After AfterClass Before BeforeClass DataProvider Group PostCondition RequiresPhp Test TestWith") {
		d.members[name] = `\PHPUnit\Framework\Attributes`
	}
	tests, _ := discover(d, frameworks.Builtin(), nil, tree)
	return tests
}

const phpunitFile = "<?php\nnamespace Shop\\Tests;\n\nuse PHPUnit\\Framework\\TestCase;\nuse PHPUnit\\Framework\\Attributes\\{After, AfterClass, Before, BeforeClass, DataProvider, Group, PostCondition, RequiresPhp, Test, TestWith};\n\n"

// TestPHPUnitTests finds the tests of a class.
func TestPHPUnitTests(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ class, want string }{
		"prefix":                  {"class A extends TestCase { public function testA() {} function testB() {} public function helper() {} }", "testA runs, testB runs"},
		"not public":              {"class A extends TestCase { protected function testA() {} private function testB() {} }", ""},
		"attribute":               {"class A extends TestCase { #[Test] public function adds() {} }", "adds runs"},
		"attribute, not public":   {"class A extends TestCase { #[Test] protected function adds() {} }", ""},
		"tag":                     {"class A extends TestCase { /** @test */ public function adds() {} }", "adds runs"},
		"comment without a tag":   {"class A extends TestCase { /** A test. */ public function adds() {} }", ""},
		"other class":             {"class A { public function testA() {} }", ""},
		"condition":               {"class A extends TestCase { #[RequiresPhp('>= 8.4')] public function testA() {} }", "testA unknown"},
		"condition in a tag":      {"class A extends TestCase { /** @requires PHP 8.4 */ public function testA() {} }", "testA unknown"},
		"group":                   {"class A extends TestCase { #[Group('a')] public function testA() {} }", "testA runs"},
		"base in the file":        {"abstract class Base extends TestCase { public function testA() {} } class A extends Base {}", "testA runs"},
		"provider that is public": {"class A extends TestCase { #[DataProvider('rows')] public function testA($x) {} public static function rows() { return [[1]]; } }", "testA runs"},
	} {
		if got := under(readPHP(t, phpunitFile+c.class)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

// hooked writes what runs before and after the first test, by the text in each hook.
func hooked(tests []*Test) string {
	if len(tests) == 0 {
		return "no test"
	}
	words := func(hooks []Hook) string {
		var out []string
		for _, h := range hooks {
			word := strings.Trim(h.Body.Tree().Source(h.Body.Span()), "{} ;")
			if !h.Ordered {
				word += "?"
			}
			out = append(out, word)
		}
		return strings.Join(out, " ")
	}
	return words(tests[0].Before) + " | " + words(tests[0].After)
}

// TestPHPUnitHooks holds the order of the hooks.
func TestPHPUnitHooks(t *testing.T) {
	t.Parallel()
	const body = " public function testA() {} }"
	for name, c := range map[string]struct{ class, want string }{
		"templates":      {"class A extends TestCase { protected function setUp(): void { a; } protected function tearDown(): void { b; }" + body, "a | b"},
		"attribute":      {"class A extends TestCase { protected function setUp(): void { a; } #[Before] protected function more() { b; }" + body, "b a | "},
		"after":          {"class A extends TestCase { #[After] protected function more() { b; } protected function tearDown(): void { a; }" + body, " | a b"},
		"tag":            {"class A extends TestCase { protected function setUp(): void { a; } /** @before */ protected function more() { b; }" + body, "b a | "},
		"two attributes": {"class A extends TestCase { #[Before] protected function one() { a; } #[Before] protected function two() { b; }" + body, "a? b? | "},
		"of the class":   {"class A extends TestCase { public static function setUpBeforeClass(): void { a; } protected function setUp(): void { b; }" + body, "a b | "},
		"each beside its template": {"class A extends TestCase { public static function setUpBeforeClass(): void { b; } #[BeforeClass] public static function i() { a; } protected function setUp(): void { d; } #[Before] protected function j() { c; }" +
			" #[After] protected function k() { f; } protected function tearDown(): void { e; } #[AfterClass] public static function l() { h; } public static function tearDownAfterClass(): void { g; }" + body, "a b c d | e f g h"},
		// The check runs before tearDown. The rows do not say so, and so the place of both is open.
		"check behind the test": {"class A extends TestCase { protected function tearDown(): void { b; } #[PostCondition] protected function more() { a; } #[After] protected function last() { c; }" + body, " | b? a? c"},
		"class, no static":      {"class A extends TestCase { #[AfterClass] public function more() { a; }" + body, " | "},
		"replaced":              {"abstract class Base extends TestCase { protected function setUp(): void { a; } } class A extends Base { protected function setUp(): void { b; }" + body, "b | "},
		"from the base":         {"abstract class Base extends TestCase { protected function setUp(): void { a; } } class A extends Base {" + body, "a | "},
	} {
		if got := hooked(readPHP(t, phpunitFile+c.class)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

// rowsOf writes the cells of the first test, or that its rows are not known.
func rowsOf(tests []*Test) string {
	if len(tests) == 0 {
		return "no test"
	}
	var out []string
	for _, r := range tests[0].Rows {
		var cells []string
		for _, c := range r.Cells {
			cells = append(cells, c.Value.Tree().Source(c.Value.Span()))
		}
		out = append(out, strings.Join(cells, ","))
	}
	if slices.ContainsFunc(tests[0].Gaps, func(g Gap) bool { return g.Reason == "the rows of the test are not known" }) {
		out = append(out, "?")
	}
	return strings.Join(out, " ")
}

func TestPHPUnitData(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ class, want string }{
		"provider":           {"#[DataProvider('rows')] public function testA($x, $y) {} public static function rows() { return [[1, 2], [3, 4]]; }", "1,2 3,4"},
		"rows with names":    {"#[DataProvider('rows')] public function testA($x) {} public static function rows() { return ['one' => [1], 'two' => [2]]; }", "1 2"},
		"yields":             {"#[DataProvider('rows')] public function testA($x) {} public static function rows() { yield [1]; yield 'two' => [2]; }", "1 2"},
		"tag":                {"/** @dataProvider rows */ public function testA($x) {} public function rows() { return [[1]]; }", "1"},
		"provider unknown":   {"#[DataProvider('rows')] public function testA($x) {}", "?"},
		"row in an argument": {"#[TestWith([1, 2])] public function testA($x, $y) {}", "?"},
	} {
		if got := rowsOf(readPHP(t, phpunitFile+"class A extends TestCase { "+c.class+" }")); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

func TestPestTests(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"it('a', function () {});": "a runs",
		"test('a', fn () => f());": "a runs",
		"todo('a');":               "a never",
		"describe('s', function () { it('a', function () {}); });":         "a runs",
		"it('a', function () {})->skip();":                                 "a never",
		"it('a', function () {})->skip('why');":                            "a never",
		"it('a', function () {})->skip(false);":                            "a runs",
		"it('a', function () {})->skip($x);":                               "a unknown",
		"it('a', function () {})->skip($x > 3);":                           "a unknown",
		"it('a', function () {})->skipOnWindows();":                        "a unknown",
		"it('a', function () {})->group('g')->todo();":                     "a never",
		"it('a', function () {}); it('b', function () {})->only();":        "a never, b runs",
		"describe('s', function () { it('a', function () {}); })->skip();": "a never",
		"namespace A; it('a', function () {});":                            "a runs",
		"function it($a, $b) {} it('a', function () {});":                  "",
	} {
		if got := under(readPHP(t, "<?php\n"+source)); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
	for source, want := range map[string]string{
		"beforeEach(function () { a; }); it('a', function () {}); afterEach(function () { b; });":                                  "a | b",
		"beforeEach(function () { a; }); describe('s', function () { beforeEach(function () { b; }); it('a', function () {}); });": "a b | ",
	} {
		if got := hooked(readPHP(t, "<?php\n"+source)); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
	for source, want := range map[string]string{
		"it('a', function ($x) {})->with([1, 2]);":               "1 2",
		"it('a', function ($x, $y) {})->with([[1, 2], [3, 4]]);": "1,2 3,4",
		"it('a', function ($x) {})->with('names');":              "?",
		"it('a', function ($x, $y) {})->with([1], [2]);":         "?",
	} {
		if got := rowsOf(readPHP(t, "<?php\n"+source)); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
	for source, want := range map[string]int{
		"it('a', function () {})->throws(\\LogicException::class);":       1,
		"it('a', function () {})->throws(\\LogicException::class, 'no');": 2,
		"it('a', function () {})->fails();":                               1,
		"it('a', function () {});":                                        -1,
	} {
		tests, got := readPHP(t, "<?php\n"+source), -1
		if len(tests) == 1 && len(tests[0].Expects) == 1 {
			got = len(tests[0].Expects[0].Operands)
		}
		if got != want {
			t.Errorf("%s: got %d operands of what it must throw, want %d", source, got, want)
		}
	}
}

// TestPlacesOfAnOperandInOrder reads a class that a call can give, and that is
// fixed if it gives none.
func TestPlacesOfAnOperandInOrder(t *testing.T) {
	t.Parallel()
	row := &frameworks.CheckRow{Operands: []frameworks.Operand{{Role: frameworks.AsFailure, At: []frameworks.Source{
		{From: "argument"}, {From: "value", Value: frameworks.Constant{Form: "text", Text: "Exception"}},
	}}}}
	for source, want := range map[string]string{
		"f($x)":    "given",
		"f()":      "Exception",
		"f(...$x)": "not known",
	} {
		tree, err := syntax.Parse("a.php", st.Surface(t, "php"), []byte("<?php\n"+source+";"))
		if err != nil {
			t.Fatal(err)
		}
		call := tree.Root()
		for call.Kind() != syntax.Call {
			call = call.Children()[0]
		}
		e, got := &engine{reader: &reader{program: &double{}, Set: frameworks.Builtin()}}, ""
		switch step := e.expects([]role{{at: call, check: row}})[0]; {
		case len(step.Gaps) == 1 && len(step.Operands) == 0:
			got = "not known"
		case len(step.Operands) == 1 && step.Operands[0].Node.Valid():
			got = "given"
		case len(step.Operands) == 1:
			got = step.Operands[0].Value.Text
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
}
