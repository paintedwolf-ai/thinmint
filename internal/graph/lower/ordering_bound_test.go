package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
)

func checkSummary(c *graph.Check) (kind, variant string, opCount int) {
	return c.Kind, c.Variant, len(c.Operands)
}

func hasOperandsGap(gt *graph.Test) bool {
	for _, u := range gt.Unknowns {
		if strings.Contains(u.Reason, "operands") {
			return true
		}
	}
	return false
}

func TestOrderingBoundsMatchAcrossForms(t *testing.T) {
	cases := []struct {
		name      string
		filesBare map[string]string
		filesWith map[string]string
		testPath  string
		wantKind  string
		wantVar   string
	}{
		{
			name:     "go_testify_method_vs_func",
			testPath: "order_test.go",
			filesBare: map[string]string{
				"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\n",
				"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	a := assert.New(t)
	a.Greater(read(1), 0)
}
`,
			},
			filesWith: map[string]string{
				"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\n",
				"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	assert.Greater(t, read(1), 0)
}
`,
			},
			wantKind: "condition",
		},
		{
			name:     "go_testify_with_message",
			testPath: "order_test.go",
			filesBare: map[string]string{
				"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\n",
				"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	a := assert.New(t)
	a.GreaterOrEqual(read(1), 0)
}
`,
			},
			filesWith: map[string]string{
				"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\n",
				"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	assert.GreaterOrEqual(t, read(1), 0, "positive")
}
`,
			},
			wantKind: "condition",
		},
		{
			name:     "py_unittest_with_message",
			testPath: "test_order.py",
			filesBare: map[string]string{
				"prod.py": "def read(n):\n    return n + 1\n",
				"test_order.py": `import unittest
from prod import read
class TestOrder(unittest.TestCase):
    def test_order(self):
        self.assertGreater(read(1), 0)
`,
			},
			filesWith: map[string]string{
				"prod.py": "def read(n):\n    return n + 1\n",
				"test_order.py": `import unittest
from prod import read
class TestOrder(unittest.TestCase):
    def test_order(self):
        self.assertGreater(read(1), 0, "positive")
`,
			},
			wantKind: "condition",
		},
		{
			name:     "js_chai_assert_with_message",
			testPath: "order.test.js",
			filesBare: map[string]string{
				"prod.js":       "export function read(n) { return n + 1; }\n",
				"order.test.js": `import { assert } from "chai"; import { read } from "./prod"; test("order", () => { assert.isAbove(read(1), 0); });`,
			},
			filesWith: map[string]string{
				"prod.js":       "export function read(n) { return n + 1; }\n",
				"order.test.js": `import { assert } from "chai"; import { read } from "./prod"; test("order", () => { assert.isAbove(read(1), 0, "positive"); });`,
			},
			wantKind: "condition",
			wantVar:  "gt",
		},
		{
			name:     "ts_chai_expect_with_message",
			testPath: "order.test.ts",
			filesBare: map[string]string{
				"prod.ts":       "export function read(n: number): number { return n + 1; }\n",
				"order.test.ts": `import { expect } from "chai"; import { read } from "./prod"; test("order", () => { expect(read(1)).to.be.at.least(0); });`,
			},
			filesWith: map[string]string{
				"prod.ts":       "export function read(n: number): number { return n + 1; }\n",
				"order.test.ts": `import { expect } from "chai"; import { read } from "./prod"; test("order", () => { expect(read(1)).to.be.at.least(0, "nonnegative"); });`,
			},
			wantKind: "condition",
			wantVar:  "ge",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bare := lowerFiles(t, tc.filesBare, tc.testPath)
			with := lowerFiles(t, tc.filesWith, tc.testPath)
			if len(bare.Checks) != 1 || len(with.Checks) != 1 {
				t.Fatalf("checks: bare=%d with=%d, want 1 each", len(bare.Checks), len(with.Checks))
			}
			if hasOperandsGap(bare) || hasOperandsGap(with) {
				t.Fatalf("unexpected operands gap: bare=%+v with=%+v", bare.Unknowns, with.Unknowns)
			}
			bk, bv, bn := checkSummary(bare.Checks[0])
			wk, wv, wn := checkSummary(with.Checks[0])
			if bk != tc.wantKind || bn != 2 {
				t.Fatalf("bare: got (%s, %s, %d operands), want (%s, _, 2)", bk, bv, bn, tc.wantKind)
			}
			// Go/Python integer literals decode as Number: "integer" rather than
			// DefaultNumber, so their bound variant is not retained yet.
			if tc.wantVar != "" && bv != tc.wantVar {
				t.Fatalf("bare: got variant %q, want %q", bv, tc.wantVar)
			}
			if wk != bk || wv != bv || wn != bn {
				t.Fatalf("with handle/message: got (%s, %s, %d operands), want (%s, %s, %d)", wk, wv, wn, bk, bv, bn)
			}
		})
	}
}

func TestOrderingMultiValueOperandsStayOpaque(t *testing.T) {
	t.Run("chai_expect_within", func(t *testing.T) {
		test := lowerFiles(t, map[string]string{
			"prod.js":       "export function read(n) { return n + 1; }\n",
			"order.test.js": `import { expect } from "chai"; import { read } from "./prod"; test("within", () => { expect(read(1)).to.be.within(0, 5, "range"); });`,
		}, "order.test.js")
		if len(test.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(test.Checks))
		}
		if c := test.Checks[0]; c.Kind != "condition" || c.Variant != "" {
			t.Fatalf("within became (%s, %s), want opaque (condition, \"\")", c.Kind, c.Variant)
		}
	})

	t.Run("testify_within_range", func(t *testing.T) {
		test := lowerFiles(t, map[string]string{
			"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\n",
			"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestWithin(t *testing.T) {
	assert.WithinRange(t, read(1), 0, 5, "range")
}
`,
		}, "order_test.go")
		if len(test.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(test.Checks))
		}
		if c := test.Checks[0]; c.Kind != "condition" || c.Variant != "" {
			t.Fatalf("WithinRange became (%s, %s), want opaque (condition, \"\")", c.Kind, c.Variant)
		}
	})

	for _, extra := range []struct {
		name string
		role frameworks.Role
	}{
		{"bound_beside_tolerance", frameworks.AsTolerance},
		{"bound_beside_matcher", frameworks.AsMatcher},
	} {
		t.Run(extra.name, func(t *testing.T) {
			s := checks.Step{
				Row:  &frameworks.CheckRow{Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Gt}},
				Kind: frameworks.Gt,
				Operands: []checks.Operand{
					{Role: frameworks.AsHandle},
					{Role: frameworks.AsBound},
					{Role: extra.role},
				},
			}
			if !slices.Contains(lacks(s), "operands") {
				t.Fatalf("%s: lacks = %v, want \"operands\"", extra.name, lacks(s))
			}
		})
	}
}

func TestOrderingMessageExpressionKeepsEffectsAndUncertainty(t *testing.T) {
	test := lowerFiles(t, map[string]string{
		"prod.go": "package demo\nfunc read(n int) int { return n + 1 }\nfunc note() string { return \"msg\" }\n",
		"order_test.go": `package demo
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	assert.Greater(t, read(1), 0, note())
}
`,
	}, "order_test.go")
	if len(test.Checks) != 1 {
		t.Fatalf("got %d checks, want 1", len(test.Checks))
	}
	c := test.Checks[0]
	if c.Kind != "condition" || len(c.Operands) != 2 || hasOperandsGap(test) {
		t.Fatalf("check = (%s, %s, %d operands, unknowns=%+v), want (condition, _, 2, no operands gap)", c.Kind, c.Variant, len(c.Operands), test.Unknowns)
	}
	var sawNote bool
	for _, op := range test.Operations {
		if op.Name == "note" {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("message call note() was dropped from operations: %+v", test.Operations)
	}

	unknownMsg := lowerFiles(t, map[string]string{
		"prod.py": "def read(n):\n    return n + 1\n",
		"test_order.py": `import unittest
from prod import read
class TestOrder(unittest.TestCase):
    def test_order(self):
        self.assertGreater(read(1), 0, external_msg())
`,
	}, "test_order.py")
	if len(unknownMsg.Checks) != 1 {
		t.Fatalf("got %d checks, want 1", len(unknownMsg.Checks))
	}
	if uc := unknownMsg.Checks[0]; uc.Kind != "condition" || len(uc.Operands) != 2 || hasOperandsGap(unknownMsg) {
		t.Fatalf("check = (%s, %s, %d operands, unknowns=%+v), want (condition, _, 2, no operands gap)", uc.Kind, uc.Variant, len(uc.Operands), unknownMsg.Unknowns)
	}
	if len(unknownMsg.Unknowns) == 0 {
		t.Fatal("unresolved message expression dropped its uncertainty")
	}
}

func TestOrderingNaNAndNegativeKeepNoOrderedComplement(t *testing.T) {
	cases := []struct {
		name     string
		files    map[string]string
		testPath string
		wantVar  string
	}{
		{
			name:     "chai_expect_nan_result",
			testPath: "order.test.js",
			files: map[string]string{
				"prod.js":       "export function read() { return NaN; }\n",
				"order.test.js": `import { expect } from "chai"; import { read } from "./prod"; test("nan", () => { expect(read()).to.be.above(0, "msg"); });`,
			},
			wantVar: "",
		},
		{
			name:     "chai_expect_negated",
			testPath: "order.test.js",
			files: map[string]string{
				"prod.js":       "export function read(n) { return n + 1; }\n",
				"order.test.js": `import { expect } from "chai"; import { read } from "./prod"; test("neg", () => { expect(read(1)).to.not.be.above(0, "msg"); });`,
			},
			wantVar: "negated",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			test := lowerFiles(t, tc.files, tc.testPath)
			if len(test.Checks) != 1 {
				t.Fatalf("got %d checks, want 1", len(test.Checks))
			}
			c := test.Checks[0]
			if c.Kind != "condition" || c.Variant != tc.wantVar {
				t.Fatalf("got (%s, %s), want (condition, %q)", c.Kind, c.Variant, tc.wantVar)
			}
		})
	}
}
