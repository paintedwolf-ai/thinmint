package checks

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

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
		// The call stays unresolved, so it may check something.
		"method of 9.6 without a row": {`$this->expectDeprecation()`, "nothing"},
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
		"class without a message":    {`expect(fn () => f())->toThrow(\LogicException::class, null)`, "must_fail(lambda failure:\\LogicException)"},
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
	shape := func(name string, arguments int) (string, Step) {
		var e Expression
		var ok bool
		source := "$this->" + name + "(" + strings.Join([]string{"$a", "$b", "$c", "$d"}[:arguments], ", ") + ")"
		readsAs(t, func(read Expression, is bool) string { e, ok = read, is; return "" }, "php", phpunitCase, phpNames{}, nil, map[string]reading{name: {source: source}})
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

// TestPHPUnitExpectations reads what PHPUnit expects of the rest of the test.
func TestPHPUnitExpectations(t *testing.T) {
	t.Parallel()
	readsSource(t, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"class":             {`$this->expectException(\LogicException::class)`, `must_fail(- failure:\LogicException)`},
		"part of a message": {`$this->expectExceptionMessage('no')`, "contains must_fail(- expected:no)"},
		"empty message":     {`$this->expectExceptionMessage('')`, "equal must_fail(- expected:)"},
		"open message":      {`$this->expectExceptionMessage($x)`, "must_fail(- expected:$x)?"},
		"whole message":     {`$this->expectExceptionMessageIs('no')`, "equal must_fail(- expected:no)"},
		"pattern":           {`$this->expectExceptionMessageMatches('/no/')`, "pattern must_fail(- expected:/no/)"},
		"code":              {`$this->expectExceptionCode(3)`, "must_fail(- expected:3)?"},
		"output":            {`$this->expectOutputString('a')`, "(- expected:a)?"},
		"no checks":         {`$this->expectNotToPerformAssertions()`, "(-)"},
	})
}

// TestPHPUnitDoubles reads the doubles of PHPUnit and the calls they expect.
func TestPHPUnitDoubles(t *testing.T) {
	t.Parallel()
	const mock = `$this->createMock(Shop::class)`
	readsAs(t, func(e Expression, ok bool) string {
		if !ok || len(e.Steps) == 0 {
			return "nothing"
		}
		s := e.Steps[len(e.Steps)-1]
		out := s.Row.Effect + " " + check(s)
		for _, by := range s.Sets {
			out += "; sets " + by.Row.Sets
		}
		if len(e.Gaps) > 0 {
			out += "; ?"
		}
		return out
	}, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"call expected once":          {mock + `->expects($this->once())->method('save')->with(3)`, "check interaction(call count:1 call:save item:3 others:fail)"},
		"never":                       {mock + `->expects(self::never())->method('save')`, "check interaction(call count:0 call:save)"},
		"number given":                {mock + `->expects($this->exactly(2))->method('save')`, "check interaction(call count:2 call:save)"},
		"at most":                     {mock + `->expects($this->atMost(2))->method('save')`, "check interaction(call count most:2 call:save)"},
		"method that is not constant": {mock + `->expects($this->once())->method($x)`, "check interaction(call count:1 call:$x)?"},
		"no method":                   {mock + `->expects($this->once())`, "check interaction(call count:1)?"},
		"rule in a variable":          {mock + `->expects($x)->method('save')`, "check interaction(call call:save)?"},
		"argument by a constraint":    {mock + `->expects($this->once())->method('save')->with($this->greaterThan(3))`, "check interaction(call count:1 call:save item:{gt(- bound:3)} others:fail)"},
		"any argument":                {mock + `->expects($this->once())->method('save')->with($this->anything())`, "check interaction(call count:1 call:save item:{} others:fail)"},
		"arguments of each call":      {mock + `->expects($this->once())->method('save')->withConsecutive([3])`, "check interaction(call count:1 call:save)?; ?"},
		"expected call with a result": {mock + `->expects($this->once())->method('save')->willReturn(3)`, "check interaction(call count:1 call:save); sets value"},
		"result by a rule":            {mock + `->expects($this->once())->method('save')->will($x)`, "check interaction(call count:1 call:save); sets implementation"},
		"from a builder":              {`$this->getMockBuilder(Shop::class)->disableOriginalConstructor()->getMock()->expects($this->once())->method('save')`, "check interaction(call count:1 call:save)"},
		"part of a class":             {`$this->getMockBuilder(Shop::class)->onlyMethods(['save'])->getMock()`, "step (- arguments:Shop); ?"},
	})
	readsAs(t, doubled, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"mock":            {mock, "double"},
		"partial mock":    {`$this->createPartialMock(Shop::class, ['save'])`, "double ?"},
		"result":          {mock + `->method('price')->willReturn(3)`, "double; double for call.price; step sets value 3"},
		"several results": {mock + `->method('price')->willReturn(3, 4)`, "double; double for call.price; step sets results 3 4"},
		"function":        {mock + `->method('price')->willReturnCallback(fn () => 3)`, "double; double for call.price; step sets implementation lambda"},
		"failure":         {mock + `->method('price')->willThrowException($e)`, "double; double for call.price; step sets failure $e"},
		"with arguments":  {mock + `->method('price')->with(3)`, "double; double for call.price; ?"},
	})
}

// TestMockery reads the doubles of Mockery and the checks of calls that were made.
func TestMockery(t *testing.T) {
	t.Parallel()
	const spy, mocked = `\Mockery::spy(Shop::class)`, `\Mockery::mock(Shop::class)`
	readsSource(t, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"call made":               {spy + `->shouldHaveReceived('save')`, "interaction(call call:save count least:1)"},
		"with an argument":        {spy + `->shouldHaveReceived('save')->with(3)->once()`, "interaction(call call:save item:3 count:1)"},
		"with a matcher":          {spy + `->shouldHaveReceived('save')->with(\Mockery::any())`, "interaction(call call:save count least:1 item:{})"},
		"at least a number":       {spy + `->shouldHaveReceived('save')->atLeast()->twice()`, "interaction(call call:save count least:1)?; ?"},
		"no call":                 {spy + `->shouldNotHaveReceived('save')`, "interaction(call call:save count:0)"},
		"expected of later calls": {mocked + `->shouldReceive('save')->once()`, "verified interaction(call call:save count:1)"},
		"expected once":           {mocked + `->expects('save')`, "verified interaction(call call:save count:1)"},
		"expected twice":          {mocked + `->expects('save')->twice()`, "verified interaction(call call:save count:2)"},
		"arguments first":         {mocked + `->shouldReceive('save')->with(3)->once()`, "verified interaction(call call:save count:1 item:3 others:expected)"},
		"arguments last":          {mocked + `->shouldReceive('save')->once()->with(3)->andReturn(4)`, "verified interaction(call call:save count:1 item:3 others:expected)"},
		"arguments of a spy":      {spy + `->shouldReceive('save')->with(3)->once()`, "verified interaction(call call:save count:1 item:3)"},
		"others let through":      {mocked + `->shouldIgnoreMissing()->expects('save')->with(3)`, "verified interaction(call call:save count:1 item:3)"},
		"not expected":            {mocked + `->shouldNotReceive('save')`, "verified interaction(call call:save count:0)"},
		"any number":              {mocked + `->shouldReceive('save')->with(3)`, ""},
		"number that is open":     {mocked + `->shouldReceive('save')->atLeast()->once()`, "?"},
	})
	readsAs(t, func(e Expression, _ bool) string {
		last := e.Steps[len(e.Steps)-1]
		return last.Row.Effect + " " + last.Subject.Source.From + " " + last.Row.Failure
	}, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"every double": {`\Mockery::close()`, "verify none throw"},
		"one double":   {mocked + `->mockery_verify()`, "verify receiver throw"},
	})
	trait := resolve.Identity{Outcome: resolve.External, Module: `\Mockery\Adapter\Phpunit`, Members: []string{"MockeryPHPUnitIntegration"}}
	if m, ok := frameworks.Builtin().Row("php", trait); !ok {
		t.Error("the trait has no row")
	} else if row, _ := m.Check(frameworks.Call{}); row == nil || row.Effect != "verify" {
		t.Errorf("the trait verifies nothing: %+v", row)
	}
	readsAs(t, doubled, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"result":                  {spy + `->shouldReceive('price')->andReturn(3)`, "double; double for call.price; step sets value 3"},
		"several results":         {spy + `->allows('price')->andReturn(3, 4)`, "double; double for call.price; step sets results 3 4"},
		"null":                    {spy + `->shouldReceive('price')->andReturnNull()`, "double; double for call.price; step sets value ?"},
		"failure":                 {spy + `->shouldReceive('price')->andThrow($e)`, "double; double for call.price; step sets failure $e"},
		"failure with a message":  {spy + `->shouldReceive('price')->andThrow(\LogicException::class, 'no')`, "double; double for call.price; ?"},
		"the class itself":        {`\Mockery::mock('overload:Shop')`, "?; "},
		"class that is not known": {`\Mockery::mock($x)`, " ?"},
	})
}

// TestChecksOfEachElement holds which checks pass for an empty list, whatever they expect.
func TestChecksOfEachElement(t *testing.T) {
	t.Parallel()
	readsAs(t, func(e Expression, ok bool) string {
		if !ok || len(e.Steps) != 1 {
			return "not read"
		}
		return strconv.FormatBool(e.Steps[0].Row.Each || e.Steps[0].States != nil && e.Steps[0].States.Each)
	}, "php", phpunitCase, phpNames{}, nil, map[string]reading{
		"each has the type":     {`$this->assertContainsOnlyInt($x)`, "true"},
		"each, as a constraint": {`$this->assertThat($x, $this->containsOnlyInt())`, "true"},
		"the list has the type": {`$this->assertIsInt($x)`, "false"},
		"one is in the list":    {`$this->assertContains(3, $x)`, "false"},
	})
}

// TestFailuresThatAnExpectedFailureTakes holds that assert_raises(Exception) passes for a
// failed check in its block, and assert_raises(StandardError) does not.
func TestFailuresThatAnExpectedFailureTakes(t *testing.T) {
	t.Parallel()
	set, parents := frameworks.Builtin(), st.Surface(t, "rb").Rules.FailureTypes.Parents
	above := map[string]bool{}
	for next := []string{"::Minitest::Assertion"}; len(next) > 0; next = next[1:] {
		bases, _ := set.Bases("rb", next[0])
		for _, b := range append(slices.Clone(bases), parents[next[0]]...) {
			above[b], next = true, append(next, b)
		}
	}
	if !above["::Exception"] || above["::StandardError"] {
		t.Errorf("a failed check of Minitest is taken for %v", above)
	}
}
