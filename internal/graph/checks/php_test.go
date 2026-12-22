package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// ambient resolves a bare name as one that a runner supplies.
type ambient struct{ fake }

func (ambient) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Call {
		n = n.One(syntax.PartCallee)
	}
	if n.Kind() != syntax.Name {
		return resolve.Identity{}
	}
	return resolve.Identity{Outcome: resolve.External, Members: []string{n.Name()}}
}

// phpunit reads an expression in a method of a PHPUnit test case or a Pest test.
func phpunit(t *testing.T) func(draft) (Expression, bool) {
	set := frameworks.Builtin()
	known := func(n syntax.Node) (Held, bool) {
		return Held{Identity: resolve.Identity{Outcome: resolve.External, Members: []string{`\PHPUnit\Framework\TestCase`}}}, n.Name() == "$this"
	}
	return func(source draft) (Expression, bool) {
		tree := st.File(t, st.Surface(t, "php"), "x", source)
		r := &reader{names: ambient{}, set: set, surface: "php", runners: []string{"pest"}, known: known}
		return r.read(tree.Root().One(syntax.PartItems), set.Row)
	}
}

// phpNames stands for the resolver, which does not answer for PHP yet.
type phpNames struct{ fake }

func (p phpNames) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		callee := n.One(syntax.PartCallee)
		if at := strings.LastIndex(callee.Name(), `\`); at >= 0 && callee.Kind() == syntax.Name {
			return resolve.Identity{Outcome: resolve.External, Module: callee.Name()[:at], Members: []string{callee.Name()[at+1:]}}
		}
		return p.Identity(callee)
	case syntax.Member:
		return p.Member(p.Identity(n.One(syntax.PartObject)), n)
	case syntax.Type:
		return p.Identity(n.One(syntax.PartName))
	case syntax.Name:
		switch name := n.Name(); {
		case slices.Contains([]string{"$this", "self", "static", "TestCase"}, name):
			return resolve.Identity{Outcome: resolve.External, Module: `\PHPUnit\Framework\TestCase`}
		case strings.HasPrefix(name, `\`):
			return resolve.Identity{Outcome: resolve.External, Module: name}
		case name == "expect":
			return resolve.Identity{Outcome: resolve.External, Members: []string{name}}
		}
	}
	return resolve.Identity{}
}

const phpunitCase = `<?php
namespace Shop\Tests;
use PHPUnit\Framework\TestCase;
class CartTest extends TestCase {
	public function testIt($x, $e) { HERE; }
}
`

// TestPHPUnitRows reads PHPUnit by the rows that come with thinmint.
func TestPHPUnitRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"expected first":               {`$this->assertEquals(3, $x)`, "equal own($x expected:3)"},
		"static":                       {`self::assertEquals(3, $x)`, "equal own($x expected:3)"},
		"late static":                  {`static::assertEquals(3, $x)`, "equal own($x expected:3)"},
		"of the class":                 {`TestCase::assertEquals(3, $x)`, "equal own($x expected:3)"},
		"of Assert":                    {`\PHPUnit\Framework\Assert::assertEquals(3, $x)`, "equal own($x expected:3)"},
		"function":                     {`\PHPUnit\Framework\assertEquals(3, $x)`, "equal own($x expected:3)"},
		"function of the project":      {`assertEquals(3, $x)`, "nothing"},
		"message":                      {`$this->assertEquals(3, $x, 'why')`, "equal own($x expected:3 message:why)"},
		"label without a meaning":      {`$this->assertEquals(3, actual: $x)`, "equal own(- expected:3)?"},
		"spread":                       {`$this->assertEquals(...$x)`, "equal own(-)?"},
		"case ignored":                 {`$this->assertStringNotContainsStringIgnoringCase('a', $x)`, "excludes ignores_case($x expected:a)"},
		"the value itself":             {`$this->assertTrue($x)`, "identity($x expected:true)"},
		"any value but one":            {`$this->assertNotTrue($x)`, "nonidentity($x expected:true)"},
		"zero is empty":                {`$this->assertEmpty("0")`, "empty(0)"},
		"elements by identity":         {`$this->assertContains(3, $x)`, "contains identical($x expected:3)"},
		"equality of the version":      {`$this->assertContainsEquals(3, $x)`, "predicate($x arguments:3)"},
		"every element":                {`$this->assertContainsOnlyInstancesOf(Item::class, $x)`, "type($x expected:Item)"},
		"outside a delta":              {`$this->assertNotEqualsWithDelta(3, $x, 1)`, "not equal own close($x expected:3 tolerance:1)"},
		"size":                         {`$this->assertCount(3, $x)`, "equal($x expected:3)"},
		"file":                         {`$this->assertFileExists($x)`, "present($x)"},
		"stored outside":               {`$this->assertStringEqualsFile('a.txt', $x)`, "snapshot($x arguments:a.txt)"},
		"method named":                 {`$this->assertObjectEquals($e, $x, 'same')`, "predicate($x predicate:same arguments:$e)"},
		"method by default":            {`$this->assertObjectEquals($e, $x)`, "predicate($x predicate:equals arguments:$e)"},
		"constraint":                   {`$this->assertThat($x, $this->equalTo(3))`, "equal own($x expected:3)"},
		"static constraint":            {`self::assertThat($x, self::isNull())`, "absent($x)"},
		"constraint negated":           {`$this->assertThat($x, $this->logicalNot($this->equalTo(3)))`, "not_equal own($x expected:3)"},
		"either":                       {`$this->assertThat($x, $this->logicalOr($this->isNull(), 3))`, "equal own($x item:{absent(-)} item:3)"},
		"case ignored in a constraint": {`$this->assertThat($x, $this->stringContains('a', false))`, "($x matcher:{?})"},
		"constraint of the project":    {`$this->assertThat($x, $this->shiny())`, "($x)?"},
		"method of the project":        {`$this->assertShiny($x)`, "nothing"},
	})
}

// TestPestRows reads Pest by the rows that come with thinmint.
func TestPestRows(t *testing.T) {
	t.Parallel()
	readsSource(t, "php", "<?php\nit('works', function () use ($x, $y) { HERE; });\n", phpNames{}, []string{"pest"}, map[string]reading{
		"by identity":                {`expect($x)->toBe(3)`, "identity($x expected:3)"},
		"by label":                   {`expect($x)->toBe(expected: 3)`, "identity($x expected:3)"},
		"negated":                    {`expect($x)->not->toBe(3)`, "nonidentity($x expected:3)"},
		"negated by a call":          {`expect($x)->not()->toBe(3)`, "nonidentity($x expected:3)"},
		"negated once":               {`expect($x)->not->toBe(3)->toBeNull()`, "nonidentity($x expected:3); absent($x)"},
		"another subject":            {`expect($x)->toBeNull()->and($y)->toBe(3)`, "absent($x); identity($y expected:3)"},
		"type":                       {`expect($x)->toBeInt()`, "equal($x expected:int)"},
		"several elements":           {`expect($x)->toContain(3, 4)`, "contains identical($x item:3 item:4)"},
		"one of several is missing":  {`expect($x)->not->toContain(3, 4)`, "not contains identical($x item:3 item:4)"},
		"in a list":                  {`expect($x)->toBeIn($y)`, "contains identical($y expected:$x)"},
		"key":                        {`expect($x)->toHaveKey('a.b')`, "has_key($x key:a.b)"},
		"key and value":              {`expect($x)->toHaveKey('a', 3)`, "has_key own($x key:a expected:3)"},
		"not that key and value":     {`expect($x)->not->toHaveKey('a', 3)`, "not has_key own($x key:a expected:3)"},
		"not that key":               {`expect($x)->not->toHaveKey('a')`, "lacks_key($x key:a)"},
		"between":                    {`expect($x)->toBeBetween(1, 3)`, "within($x bound:1 bound:3)"},
		"class thrown":               {`expect(fn () => f())->toThrow(\LogicException::class)`, "must_fail(lambda failure:\\LogicException)"},
		"class and message":          {`expect(fn () => f())->toThrow(\LogicException::class, 'no')`, "contains must_fail(lambda failure:\\LogicException expected:no)"},
		"class or message":           {`expect(fn () => f())->toThrow('no')`, "?"},
		"nothing thrown":             {`expect(fn () => f())->not->toThrow(\LogicException::class)`, "not must_fail(lambda failure:\\LogicException)"},
		"expectation of the project": {`expect($x)->toShine()`, "?"},
		"member of the subject":      {`expect($x)->name->toBe(3)`, "?"},
		"of each element":            {`expect($x)->each->toBe(3)`, "?"},
	})
}

// TestPHPUnitTwins holds each assertion against its opposite: with the same
// arguments, one passes exactly when the other fails.
func TestPHPUnitTwins(t *testing.T) {
	t.Parallel()
	read := phpunit(t)
	shape := func(name string, arguments int) (string, Step) {
		var a []draft
		for _, n := range []string{"$a", "$b", "$c", "$d"}[:arguments] {
			a = append(a, st.Name(n))
		}
		e, ok := read(on("$this."+name, a...))
		if !ok || len(e.Steps) != 1 || len(e.Gaps)+len(e.Steps[0].Gaps)+len(e.Steps[0].Unknown) > 0 {
			t.Errorf("%s with %d arguments is not known: %s", name, arguments, said(e, ok))
			return "", Step{}
		}
		s := e.Steps[0]
		return strings.TrimPrefix(strings.TrimPrefix(check(s), "not "), string(s.Kind)), s
	}
	pairs := map[int]string{
		2: `assertTrue assertNotTrue
assertFalse assertNotFalse
assertNull assertNotNull
assertEmpty assertNotEmpty
assertIsArray assertIsNotArray
assertIsBool assertIsNotBool
assertIsFloat assertIsNotFloat
assertIsInt assertIsNotInt
assertIsObject assertIsNotObject
assertIsString assertIsNotString
assertIsNumeric assertIsNotNumeric
assertIsScalar assertIsNotScalar
assertIsCallable assertIsNotCallable
assertIsIterable assertIsNotIterable
assertIsResource assertIsNotResource
assertIsClosedResource assertIsNotClosedResource
assertContainsOnlyArray assertContainsNotOnlyArray
assertContainsOnlyBool assertContainsNotOnlyBool
assertContainsOnlyFloat assertContainsNotOnlyFloat
assertContainsOnlyInt assertContainsNotOnlyInt
assertContainsOnlyObject assertContainsNotOnlyObject
assertContainsOnlyString assertContainsNotOnlyString
assertContainsOnlyNull assertContainsNotOnlyNull
assertContainsOnlyNumeric assertContainsNotOnlyNumeric
assertContainsOnlyScalar assertContainsNotOnlyScalar
assertContainsOnlyCallable assertContainsNotOnlyCallable
assertContainsOnlyIterable assertContainsNotOnlyIterable
assertContainsOnlyResource assertContainsNotOnlyResource
assertContainsOnlyClosedResource assertContainsNotOnlyClosedResource
assertFileExists assertFileDoesNotExist
assertFileExists assertFileNotExists
assertDirectoryExists assertDirectoryDoesNotExist
assertDirectoryExists assertDirectoryNotExists
assertIsReadable assertIsNotReadable
assertIsReadable assertNotIsReadable
assertIsWritable assertIsNotWritable
assertIsWritable assertNotIsWritable
assertFileIsReadable assertFileIsNotReadable
assertFileIsReadable assertFileNotIsReadable
assertFileIsWritable assertFileIsNotWritable
assertFileIsWritable assertFileNotIsWritable
assertDirectoryIsReadable assertDirectoryIsNotReadable
assertDirectoryIsReadable assertDirectoryNotIsReadable
assertDirectoryIsWritable assertDirectoryIsNotWritable
assertDirectoryIsWritable assertDirectoryNotIsWritable`,
		3: `assertEquals assertNotEquals
assertSame assertNotSame
assertEqualsCanonicalizing assertNotEqualsCanonicalizing
assertEqualsIgnoringCase assertNotEqualsIgnoringCase
assertCount assertNotCount
assertSameSize assertNotSameSize
assertContains assertNotContains
assertContainsEquals assertNotContainsEquals
assertArrayHasKey assertArrayNotHasKey
assertObjectHasProperty assertObjectNotHasProperty
assertObjectHasAttribute assertObjectNotHasAttribute
assertClassHasAttribute assertClassNotHasAttribute
assertClassHasStaticAttribute assertClassNotHasStaticAttribute
assertStringContainsString assertStringNotContainsString
assertStringContainsStringIgnoringCase assertStringNotContainsStringIgnoringCase
assertStringEqualsStringIgnoringWhitespace assertStringNotEqualsStringIgnoringWhitespace
assertStringStartsWith assertStringStartsNotWith
assertStringEndsWith assertStringEndsNotWith
assertMatchesRegularExpression assertDoesNotMatchRegularExpression
assertRegExp assertNotRegExp
assertStringMatchesFormat assertStringNotMatchesFormat
assertStringMatchesFormatFile assertStringNotMatchesFormatFile
assertInstanceOf assertNotInstanceOf
assertContainsOnlyInstancesOf assertContainsNotOnlyInstancesOf
assertJsonStringEqualsJsonString assertJsonStringNotEqualsJsonString
assertJsonStringEqualsJsonFile assertJsonStringNotEqualsJsonFile
assertJsonFileEqualsJsonFile assertJsonFileNotEqualsJsonFile
assertXmlStringEqualsXmlString assertXmlStringNotEqualsXmlString
assertXmlStringEqualsXmlStringConsideringComments assertXmlStringNotEqualsXmlStringConsideringComments
assertXmlStringEqualsXmlFile assertXmlStringNotEqualsXmlFile
assertXmlStringEqualsXmlFileConsideringComments assertXmlStringNotEqualsXmlFileConsideringComments
assertXmlFileEqualsXmlFile assertXmlFileNotEqualsXmlFile
assertXmlFileEqualsXmlFileConsideringComments assertXmlFileNotEqualsXmlFileConsideringComments
assertStringEqualsFile assertStringNotEqualsFile
assertStringEqualsFileCanonicalizing assertStringNotEqualsFileCanonicalizing
assertStringEqualsFileIgnoringCase assertStringNotEqualsFileIgnoringCase
assertStringEqualsFileIgnoringWhitespace assertStringNotEqualsFileIgnoringWhitespace
assertFileEquals assertFileNotEquals
assertFileEqualsCanonicalizing assertFileNotEqualsCanonicalizing
assertFileEqualsIgnoringCase assertFileNotEqualsIgnoringCase
assertFileEqualsFileIgnoringWhitespace assertFileNotEqualsFileIgnoringWhitespace`,
		4: `assertEqualsWithDelta assertNotEqualsWithDelta
assertContainsOnly assertNotContainsOnly
assertObjectEquals assertObjectNotEquals`,
	}
	for arguments, lines := range pairs {
		for _, pair := range strings.Split(lines, "\n") {
			one, other, _ := strings.Cut(pair, " ")
			says, s := shape(one, arguments)
			against, not := shape(other, arguments)
			opposite, has := s.Kind.Negate()
			if says != against || !(s.Kind == not.Kind && s.Negated != not.Negated || has && opposite == not.Kind && s.Negated == not.Negated) {
				t.Errorf("%s and %s are no opposites", one, other)
			}
		}
	}
}
