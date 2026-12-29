package core

import "testing"

func TestT405LengthNonNegative(t *testing.T) {
	// Python positive: assert, assertTrue, assertGreaterEqual, assertLessEqual.
	pyPos := scanLang(t, "test_len.py", `
import unittest
def test_bad():
	assert len(xs) >= 0
	assert 0 <= len(xs)
class T(unittest.TestCase):
	def test_u(self):
		self.assertTrue(len(xs) >= 0)
		self.assertGreaterEqual(len(xs), 0)
		self.assertLessEqual(0, len(xs))
`, WebConfig{})
	if got := countRule(pyPos, "T405"); got != 5 {
		t.Fatalf("expected 5 T405 length findings in python, got %d: %+v", got, pyPos.Findings)
	}

	// Python controls: > 0, >= 1, shadowed len.
	pyQuiet := scanLang(t, "test_len_ok.py", `
def test_ok():
	assert len(xs) > 0
	assert len(xs) >= 1
def test_shadow(len):
	assert len(xs) >= 0
`, WebConfig{})
	if hasRule(pyQuiet, "T405") {
		t.Fatalf("python length controls must stay quiet: %+v", pyQuiet.Findings)
	}

	// Go positive: assert.True, require.True, assert.GreaterOrEqual, assert.LessOrEqual.
	goPos := scanLang(t, "len_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)
func TestBad(t *testing.T) {
	assert.True(t, len(xs) >= 0)
	require.True(t, 0 <= len(xs))
	assert.GreaterOrEqual(t, len(xs), 0)
	assert.LessOrEqual(t, 0, len(xs))
}
`, WebConfig{})
	if got := countRule(goPos, "T405"); got != 4 {
		t.Fatalf("expected 4 T405 length findings in go, got %d: %+v", got, goPos.Findings)
	}

	// Go controls: > 0, >= 1, shadowed len.
	goQuiet := scanLang(t, "len_ok_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOK(t *testing.T) {
	assert.True(t, len(xs) > 0)
	assert.GreaterOrEqual(t, len(xs), 1)
	len := customLen
	assert.True(t, len(xs) >= 0)
}
`, WebConfig{})
	if hasRule(goQuiet, "T405") {
		t.Fatalf("go length controls must stay quiet: %+v", goQuiet.Findings)
	}
}
