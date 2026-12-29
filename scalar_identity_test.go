package main

import "testing"

func TestScalarIdentity(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r := lossScan(t, nil, map[string]string{
				"scalar.test." + ext: `
import {expect, test} from 'vitest'
test('sameBoolean', () => { expect(false).toBe(false) })
test('sameNumber', () => { expect(0x1).toBe(1.0) })
test('sameBig', () => { expect(1n).toBe(0x1n) })
test('sameText', () => { expect('a').toBe('\x61') })
test('mixedLeft', () => { expect(1n).toBe(1) })
test('mixedRight', () => { expect(1).toBe(1n) })
test('mixedText', () => { expect('1').toBe(1) })
test('caseSensitive', () => { expect('a').toBe('A') })
test('negativeZero', () => { expect(-0).toBe(0) })
test('positiveZero', () => { expect(0).toBe(-0) })
test('notANumber', () => { expect(NaN).toBe(NaN) })
test('partialText', () => { expect('\uD800').toBe('\uD801') })
test('shadowName', () => { const NaN = {}; expect(NaN).toBe({}) })
test('twoObjects', () => { expect({}).toBe({}) })
test('opposite', () => { expect(false).not.toBe(false) })
test('expectsSettlement', () => { expect(1).resolves.toBe(1) })
test('argumentGap', () => { expect(1).toBe(1, 2) })
test('realSibling', () => { expect(true).toBe(true); expect(read()).toBe(2) })
`,
			})
			for _, name := range []string{"sameBoolean", "sameNumber", "sameBig", "sameText"} {
				if !hasRuleForTest(*r, "T405", name) {
					t.Errorf("%s: missed agreement of scalar literals", name)
				}
			}
			for _, name := range []string{"mixedLeft", "mixedRight", "mixedText", "caseSensitive", "negativeZero", "positiveZero", "notANumber", "partialText", "shadowName", "twoObjects", "opposite", "expectsSettlement", "argumentGap", "realSibling"} {
				if hasRuleForTest(*r, "T405", name) {
					t.Errorf("%s: unsound constant", name)
				}
			}
		})
	}
}

func TestScalarIdentityOutsideValueMatchers(t *testing.T) {
	t.Parallel()
	r := lossScan(t, nil, map[string]string{
		"scalar_test.go": `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestEquality(t *testing.T) { assert.Equal(t, 1, 1) }
func TestPointer(t *testing.T) { assert.Same(t, 1, 1) }`,
		"test_scalar.py": `import unittest
class Scalars(unittest.TestCase):
    def test_equality(self):
        self.assertEqual(1001, 1001)
    def test_identity(self):
        self.assertIs(1001, 1001)`,
	})
	if r.Run.Tests != 4 || r.Run.Checks != 4 {
		t.Fatal("expected all equality and identity comparisons to be recognized")
	}
	for _, name := range []string{"TestEquality", "test_equality"} {
		if !hasRuleForTest(*r, "T405", name) {
			t.Errorf("%s: missed direct equality", name)
		}
	}
	for _, name := range []string{"TestPointer", "test_identity"} {
		if hasRuleForTest(*r, "T405", name) {
			t.Errorf("%s: scalar equality does not prove identity", name)
		}
	}
}
