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

	// Python controls: > 0, >= 1, shadowed len (including inside pytest.raises).
	pyQuiet := scanLang(t, "test_len_ok.py", `
import pytest
def test_ok():
	assert len(xs) > 0
	assert len(xs) >= 1
def test_shadow(len):
	assert len(xs) >= 0
def test_shadow_in_raises(len):
	with pytest.raises(ValueError) as e:
		load()
		assert len(xs) >= 0
def test_rebind_in_raises():
	with pytest.raises(ValueError) as e:
		len = custom_len
		assert len(xs) >= 0
def test_for_len(fs):
	for len in fs:
		assert len(xs) >= 0
def test_nested_def_len():
	def len(x):
		return -1
	assert len(xs) >= 0
`, WebConfig{})
	if hasRule(pyQuiet, "T405") {
		t.Fatalf("python length controls must stay quiet: %+v", pyQuiet.Findings)
	}

	// Python control: star import drops builtin len.
	pyStar := scanLang(t, "test_len_star.py", `
from custom import *
def test_star():
	assert len(xs) >= 0
`, WebConfig{})
	if hasRule(pyStar, "T405") {
		t.Fatalf("python star import must keep T405 len quiet: %+v", pyStar.Findings)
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

	// Go positive: plain if len(xs) < 0 / 0 > len(xs) with failing t.
	goPlainPos := scanLang(t, "len_plain_test.go", `package p
import "testing"
func TestPlainBad(t *testing.T) {
	if len(xs) < 0 {
		t.Fatal("negative")
	}
	if 0 > len(xs) {
		t.Errorf("negative")
	}
}
`, WebConfig{})
	if got := countRule(goPlainPos, "T405"); got != 2 {
		t.Fatalf("expected 2 T405 plain go length findings, got %d: %+v", got, goPlainPos.Findings)
	}

	// Go controls: > 0, >= 1, shadowed local len, else branch, < 1, == 0, func len in same file.
	goQuiet := scanLang(t, "len_ok_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOK(t *testing.T) {
	assert.True(t, len(xs) > 0)
	assert.GreaterOrEqual(t, len(xs), 1)
	if len(xs) < 1 {
		t.Fatal("empty")
	}
	if len(xs) == 0 {
		t.Fatal("empty")
	}
	if len(xs) < 0 {
		t.Fatal("negative")
	} else {
		t.Log("ok")
	}
	len := customLen
	assert.True(t, len(xs) >= 0)
	if len(xs) < 0 {
		t.Fatal("negative")
	}
}
`, WebConfig{})
	if hasRule(goQuiet, "T405") {
		t.Fatalf("go length controls must stay quiet: %+v", goQuiet.Findings)
	}

	// Go control: package-level func len shadows builtin len across the file.
	goFuncLen := scanLang(t, "len_func_test.go", `package p
import "testing"
func len(x []int) int { return -1 }
func TestFuncLen(t *testing.T) {
	if len(xs) < 0 {
		t.Fatal("negative")
	}
}
`, WebConfig{})
	if hasRule(goFuncLen, "T405") {
		t.Fatalf("go func len shadow must stay quiet: %+v", goFuncLen.Findings)
	}

	// Go controls: parameter, package var/const, and import named len all shadow builtin len.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"param_len", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestParamLen(t *testing.T) {
	fn := func(len func([]int) int) {
		assert.True(t, len(xs) >= 0)
	}
	_ = fn
}
`},
		{"var_len", `package p
import "testing"
func TestVarLen(t *testing.T) {
	if len(xs) < 0 {
		t.Fatal("negative")
	}
}
var len = func(x []int) int { return -1 }
`},
		{"import_len", `package p
import (
	"testing"
	len "example.com/customlen"
)
func TestImportLen(t *testing.T) {
	if len(xs) < 0 {
		t.Fatal("negative")
	}
}
`},
	} {
		res := scanLang(t, tc.name+"_test.go", tc.src, WebConfig{})
		if hasRule(res, "T405") {
			t.Fatalf("go %s shadow must stay quiet: %+v", tc.name, res.Findings)
		}
	}
}
