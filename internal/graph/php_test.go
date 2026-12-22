package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func buildPHPTest(t *testing.T, files map[string]string) []*Test {
	t.Helper()
	return withTables(t, fw.Builtin(), files)
}

func phpHasUnknown(test *Test, reason string) bool {
	return slices.ContainsFunc(test.Unknowns, func(u *Unknown) bool {
		return u.Reason == reason
	})
}

func TestPHPUnitDiscoveryForms(t *testing.T) {
	pos := buildPHPTest(t, map[string]string{
		"CalcTest.php": `<?php
use PHPUnit\Framework\TestCase;
use PHPUnit\Framework\Attributes\Test;

class CalcTest extends TestCase {
    public function testByName(): void {
        $this->assertSame(3, f(1));
    }

    #[Test]
    public function byAttribute(): void {
        self::assertSame(3, f(1));
    }

    /** @test */
    public function byAnnotation(): void {
        static::assertSame(3, f(1));
    }

    private function testPrivateHelper(): void {
        $this->assertSame(3, f(1));
    }

    /** @testing not a test tag */
    public function notAnnotated(): void {
        $this->assertSame(3, f(1));
    }
}
`,
	})
	if len(pos) != 3 {
		t.Fatalf("expected 3 PHPUnit tests, got %d", len(pos))
	}
	names := []string{pos[0].Name, pos[1].Name, pos[2].Name}
	for _, want := range []string{"CalcTest::testByName", "CalcTest::byAttribute", "CalcTest::byAnnotation"} {
		if !slices.Contains(names, want) {
			t.Errorf("missing expected test %q in %v", want, names)
		}
	}

	// Control: non-TestCase class without #[Test] registers zero tests.
	ctrl := buildPHPTest(t, map[string]string{
		"tests/Helper.php": `<?php
class Helper {
    public function testNotATest(): void {
        $this->assertSame(3, f(1));
    }
}
`,
	})
	if len(ctrl) != 0 {
		t.Fatalf("expected 0 tests in plain helper class, got %d", len(ctrl))
	}
}

func TestPHPUnitAndPestSameRoles(t *testing.T) {
	phpunit := buildPHPTest(t, map[string]string{
		"SameTest.php": `<?php
use PHPUnit\Framework\TestCase;

class SameTest extends TestCase {
    public function testSame(): void {
        $this->assertSame(3, f(1));
    }
}
`,
	})
	pest := buildPHPTest(t, map[string]string{
		"tests/SamePest.php": `<?php
test('same', function (): void {
    expect(f(1))->toBe(3);
});
`,
	})
	if len(phpunit) != 1 || len(pest) != 1 {
		t.Fatalf("expected 1 test each, got phpunit=%d pest=%d", len(phpunit), len(pest))
	}
	if len(phpunit[0].Checks) != 1 || len(pest[0].Checks) != 1 {
		t.Fatalf("expected 1 check each, got phpunit=%d pest=%d", len(phpunit[0].Checks), len(pest[0].Checks))
	}
	pc, ec := phpunit[0].Checks[0], pest[0].Checks[0]
	if pc.Kind != "identity" || ec.Kind != "identity" {
		t.Fatalf("expected identity kind for both, got phpunit=%q pest=%q", pc.Kind, ec.Kind)
	}
	if len(pc.Operands) != 2 || len(ec.Operands) != 2 {
		t.Fatalf("expected 2 operands each, got phpunit=%d pest=%d", len(pc.Operands), len(ec.Operands))
	}
	if pc.Operands[0].Kind != "call" || pc.Operands[0].Name != "f" || pc.Operands[1].Raw != "3" {
		t.Errorf("phpunit operand roles wrong: actual=%+v expected=%+v", pc.Operands[0], pc.Operands[1])
	}
	if ec.Operands[0].Kind != "call" || ec.Operands[0].Name != "f" || ec.Operands[1].Raw != "3" {
		t.Errorf("pest operand roles wrong: actual=%+v expected=%+v", ec.Operands[0], ec.Operands[1])
	}
}

func TestPHPPestClosuresBeforeEachAndNegation(t *testing.T) {
	pos := buildPHPTest(t, map[string]string{
		"tests/PestFlow.php": `<?php
beforeEach(function (): void {
    $this->val = f(1);
});

it('checks setup value', function (): void {
    expect($this->val)->toBe(3)->and($this->val)->not->toBeNull();
});
`,
	})
	if len(pos) != 1 {
		t.Fatalf("expected 1 Pest test, got %d", len(pos))
	}
	if pos[0].Framework != "pest" {
		t.Errorf("framework = %q, want pest", pos[0].Framework)
	}
	if len(pos[0].Checks) != 2 {
		t.Fatalf("expected 2 checks, got %d", len(pos[0].Checks))
	}
	if pos[0].Checks[0].Kind != "identity" || pos[0].Checks[0].Operands[0].Kind != "call" || pos[0].Checks[0].Operands[0].Name != "f" {
		t.Errorf("first check did not flow through beforeEach: %+v", pos[0].Checks[0])
	}
	if pos[0].Checks[1].Kind != "present" {
		t.Errorf("second check (not->toBeNull) kind = %q, want present", pos[0].Checks[1].Kind)
	}

	// Control: beforeEach sets a constant instead of calling f(1).
	ctrl := buildPHPTest(t, map[string]string{
		"tests/PestFlow.php": `<?php
beforeEach(function (): void {
    $this->val = 3;
});

it('checks setup value', function (): void {
    expect($this->val)->toBe(3);
});
`,
	})
	if len(ctrl) != 1 || len(ctrl[0].Checks) != 1 {
		t.Fatalf("expected 1 test with 1 check in control")
	}
	if ctrl[0].Checks[0].Operands[0].Kind == "call" {
		t.Errorf("control should not bind call f(1), got %+v", ctrl[0].Checks[0].Operands[0])
	}
}

func TestPHPUnitExpectException(t *testing.T) {
	// Positive: expectException before a single call binds a throws check cleanly.
	single := buildPHPTest(t, map[string]string{
		"ThrowsTest.php": `<?php
use PHPUnit\Framework\TestCase;

class ThrowsTest extends TestCase {
    public function testThrows(): void {
        $this->expectException(\RuntimeException::class);
        risky(1);
    }
}
`,
	})
	if len(single) != 1 {
		t.Fatalf("expected 1 test, got %d", len(single))
	}
	if phpHasUnknown(single[0], "ambiguous expected exception") {
		t.Errorf("single call after expectException should not be ambiguous: %+v", single[0].Unknowns)
	}
	if !slices.ContainsFunc(single[0].Checks, func(c *Check) bool { return c.Kind == "throws" }) {
		t.Errorf("expected throws check for single call, got %+v", single[0].Checks)
	}

	// Countercase: expectException before two calls does not say which call must throw.
	twoCalls := buildPHPTest(t, map[string]string{
		"ThrowsTest.php": `<?php
use PHPUnit\Framework\TestCase;

class ThrowsTest extends TestCase {
    public function testAmbiguous(): void {
        $this->expectException(\RuntimeException::class);
        prepare(1);
        risky(2);
    }
}
`,
	})
	if len(twoCalls) != 1 {
		t.Fatalf("expected 1 test, got %d", len(twoCalls))
	}
	if !phpHasUnknown(twoCalls[0], "ambiguous expected exception") {
		t.Errorf("expected ambiguous expected exception unknown for two calls, got %+v", twoCalls[0].Unknowns)
	}
	if slices.ContainsFunc(twoCalls[0].Checks, func(c *Check) bool { return c.Kind == "throws" }) {
		t.Errorf("two calls after expectException must not emit an unambiguous throws check")
	}
}

func TestPHPStopBoundaries(t *testing.T) {
	// 1. #[DataProvider] stays unresolved.
	dp := buildPHPTest(t, map[string]string{
		"ProviderTest.php": `<?php
use PHPUnit\Framework\TestCase;
use PHPUnit\Framework\Attributes\DataProvider;

class ProviderTest extends TestCase {
    #[DataProvider('provideCases')]
    public function testCases(int $a, int $b): void {
        $this->assertSame($b, f($a));
    }
}
`,
	})
	if len(dp) != 1 {
		t.Fatalf("expected 1 test, got %d", len(dp))
	}
	if len(dp[0].Unknowns) == 0 {
		t.Errorf("#[DataProvider] test must remain unresolved")
	}

	// 2. Trait-supplied assertion stays unresolved while claims about other values stand.
	trait := buildPHPTest(t, map[string]string{
		"TraitTest.php": `<?php
use PHPUnit\Framework\TestCase;

class TraitTest extends TestCase {
    use CustomAssertions;

    public function testTraitAssertion(): void {
        $a = f(1);
        $b = g(2);
        $this->assertDomainValid($a);
        $this->assertSame(5, $b);
    }
}
`,
	})
	if len(trait) != 1 {
		t.Fatalf("expected 1 test, got %d", len(trait))
	}
	if len(trait[0].Unknowns) == 0 {
		t.Errorf("trait-supplied assertion must record an unknown")
	}
	if !slices.ContainsFunc(trait[0].Checks, func(c *Check) bool {
		return c.Kind == "identity" && len(c.Operands) == 2 && c.Operands[0].Name == "g" && c.Operands[1].Raw == "5"
	}) {
		t.Errorf("claim about other value g(2) should still stand, checks=%+v", trait[0].Checks)
	}

	// 3. Pest custom expectation stays unresolved while claims about other values stand.
	customPest := buildPHPTest(t, map[string]string{
		"tests/CustomExpect.php": `<?php
test('custom expectation', function (): void {
    $a = f(1);
    $b = g(2);
    expect($a)->toBeDomainValid();
    expect($b)->toBe(5);
});
`,
	})
	if len(customPest) != 1 {
		t.Fatalf("expected 1 test, got %d", len(customPest))
	}
	if !phpHasUnknown(customPest[0], "unmodeled assertion") {
		t.Errorf("Pest custom expectation must record unmodeled assertion, got %+v", customPest[0].Unknowns)
	}
	if !slices.ContainsFunc(customPest[0].Checks, func(c *Check) bool {
		return c.Kind == "identity" && len(c.Operands) == 2 && c.Operands[0].Name == "g" && c.Operands[1].Raw == "5"
	}) {
		t.Errorf("claim about other value g(2) should still stand, checks=%+v", customPest[0].Checks)
	}
}

func TestPHPCommonControls(t *testing.T) {
	// 1. Renamed import binds PHPUnit Assert.
	renamed := buildPHPTest(t, map[string]string{
		"RenamedTest.php": `<?php
use PHPUnit\Framework\TestCase;
use PHPUnit\Framework\Assert as A;

class RenamedTest extends TestCase {
    public function testRenamed(): void {
        A::assertSame(3, f(1));
    }
}
`,
	})
	if len(renamed) != 1 || len(renamed[0].Checks) != 1 || renamed[0].Checks[0].Kind != "identity" {
		t.Fatalf("renamed Assert import should bind identity check, got %+v", renamed)
	}

	// 2. Unrelated class with same spelling does NOT bind.
	unrelated := buildPHPTest(t, map[string]string{
		"UnrelatedTest.php": `<?php
use PHPUnit\Framework\TestCase;
use App\MyAssert as Assert;

class UnrelatedTest extends TestCase {
    public function testUnrelated(): void {
        Assert::assertSame(3, f(1));
    }
}
`,
	})
	if len(unrelated) != 1 || len(unrelated[0].Checks) != 0 {
		t.Fatalf("unrelated Assert class must not bind as PHPUnit check, got %+v", unrelated[0].Checks)
	}

	// 3. Message-only argument is ignored as an operand.
	msgOnly := buildPHPTest(t, map[string]string{
		"MsgTest.php": `<?php
use PHPUnit\Framework\TestCase;

class MsgTest extends TestCase {
    public function testMsgOnly(): void {
        $this->assertTrue(true, f(1));
    }
}
`,
	})
	if len(msgOnly) != 1 || len(msgOnly[0].Checks) != 1 {
		t.Fatalf("expected 1 check for assertTrue with message")
	}
	for _, op := range msgOnly[0].Checks[0].Operands {
		if op.Kind == "call" && op.Name == "f" {
			t.Errorf("message-only argument f(1) must not become a check operand")
		}
	}

	// 4. Shadowed Pest global expect() does not bind.
	shadowed := buildPHPTest(t, map[string]string{
		"tests/ShadowPest.php": `<?php
function expect($v) { return $v; }

test('shadowed', function (): void {
    expect(f(1))->toBe(3);
});
`,
	})
	if len(shadowed) != 1 {
		t.Fatalf("expected 1 test, got %d", len(shadowed))
	}
	if len(shadowed[0].Checks) != 0 {
		t.Errorf("shadowed local expect() must not bind as Pest check, got %+v", shadowed[0].Checks)
	}

	// 5. Local method overriding assertSame shadows PHPUnit assertion.
	localOverride := buildPHPTest(t, map[string]string{
		"OverrideTest.php": `<?php
use PHPUnit\Framework\TestCase;

class OverrideTest extends TestCase {
    private function assertSame($a, $b): void {}

    public function testOverride(): void {
        $this->assertSame(3, f(1));
    }
}
`,
	})
	if len(localOverride) != 1 || len(localOverride[0].Checks) != 0 {
		t.Errorf("locally overridden assertSame must not bind as PHPUnit check, got %+v", localOverride[0].Checks)
	}

	// 6. Skipped Pest test via ->skip().
	skippedPest := buildPHPTest(t, map[string]string{
		"tests/SkipPest.php": `<?php
test('skipped', function (): void {
    expect(f(1))->toBe(3);
})->skip();
`,
	})
	if len(skippedPest) != 1 || !skippedPest[0].Skipped {
		t.Errorf("Pest test with ->skip() should be marked Skipped")
	}

	// 7. Unary type checks (assertIsString / toBeInt) bind type checks cleanly.
	unaryType := buildPHPTest(t, map[string]string{
		"TypeTest.php": `<?php
use PHPUnit\Framework\TestCase;

class TypeTest extends TestCase {
    public function testTypes(): void {
        $this->assertIsString(f(1));
    }
}
`,
		"tests/PestType.php": `<?php
test('types', function (): void {
    expect(f(1))->toBeInt();
});
`,
	})
	if len(unaryType) != 2 {
		t.Fatalf("expected 2 unary type tests, got %d", len(unaryType))
	}
	for _, u := range unaryType {
		if len(u.Checks) != 1 || u.Checks[0].Kind != "type" || !u.Checks[0].Fatal {
			t.Errorf("test %q expected 1 fatal type check, got %+v", u.Name, u.Checks)
		}
	}

	// 8. Pest ->each() higher-order proxy stays unmodeled instead of misbinding actual.
	eachProxy := buildPHPTest(t, map[string]string{
		"tests/EachPest.php": `<?php
test('each proxy', function (): void {
    expect('Foobar')->each()->toEqual('Foobar');
});
`,
	})
	if len(eachProxy) != 1 || !phpHasUnknown(eachProxy[0], "unmodeled assertion") {
		t.Errorf("Pest ->each() should record unmodeled assertion, got %+v", eachProxy)
	}
	if slices.ContainsFunc(eachProxy[0].Checks, func(c *Check) bool { return c.Kind == "equal" }) {
		t.Errorf("Pest ->each()->toEqual must not bind equal directly to the outer subject")
	}

	// 9. Pest toMatchSnapshot emits snapshot variant with unknown expected operand, distinct from toBe.
	snap := buildPHPTest(t, map[string]string{
		"tests/SnapPest.php": `<?php
test('snap', function (): void {
    expect(f(1))->toMatchSnapshot();
});
test('exact', function (): void {
    expect(f(1))->toBe(3);
});
`,
	})
	if len(snap) != 2 {
		t.Fatalf("got %d Pest snapshot tests, want 2", len(snap))
	}
	if len(snap[0].Checks) != 1 || snap[0].Checks[0].Kind != "equal" || snap[0].Checks[0].Variant != "snapshot" {
		t.Fatalf("Pest toMatchSnapshot check = %+v, want equal with variant=snapshot", snap[0].Checks)
	}
	if len(snap[0].Checks[0].Operands) != 2 || snap[0].Checks[0].Operands[0].Name != "f" || !snap[0].Checks[0].Operands[1].Unknown {
		t.Errorf("Pest toMatchSnapshot operands = %+v, want [f, unknown]", snap[0].Checks[0].Operands)
	}
	if len(snap[1].Checks) != 1 || snap[1].Checks[0].Variant == "snapshot" {
		t.Errorf("Pest toBe check = %+v, must not carry snapshot variant", snap[1].Checks)
	}
}
