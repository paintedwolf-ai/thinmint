package main

import (
	"testing"
)

func TestTF06ExecutionOnlyT702(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python no-check production call reports T702",
			files: map[string]string{
				"cart.py":      "def total(x):\n    return x + 1\n",
				"test_cart.py": "from cart import total\n\ndef test_total():\n    total(1)\n",
			},
			want: true,
		},
		{
			name: "python print-only test reports T702",
			files: map[string]string{
				"cart.py":      "def total(x):\n    return x + 1\n",
				"test_cart.py": "from cart import total\n\ndef test_print():\n    print(total(1))\n",
			},
			want: true,
		},
		{
			name: "python unknown helper withholds T702",
			files: map[string]string{
				"cart.py":      "def total(x):\n    return x + 1\n",
				"test_cart.py": "from cart import total\n\ndef test_helper():\n    verify_extern(total(1))\n",
			},
			want: false,
		},
		{
			name: "python skipped test clears T702",
			files: map[string]string{
				"cart.py":      "def total(x):\n    return x + 1\n",
				"test_cart.py": "import pytest\nfrom cart import total\n\n@pytest.mark.skip\ndef test_skip():\n    total(1)\n",
			},
			want: false,
		},
		{
			name: "python normal check clears T702",
			files: map[string]string{
				"cart.py":      "def total(x):\n    return x + 1\n",
				"test_cart.py": "from cart import total\n\ndef test_ok():\n    assert total(1) == 2\n",
			},
			want: false,
		},
		{
			name: "go no-check production call reports T702",
			files: map[string]string{
				"cart.go":      "package cart\nfunc Total(x int) int { return x + 1 }\n",
				"cart_test.go": "package cart\nimport \"testing\"\nfunc TestTotal(t *testing.T) {\n\t_ = Total(1)\n}\n",
			},
			want: true,
		},
		{
			name: "go Example with Output comment clears T702",
			files: map[string]string{
				"cart.go":      "package cart\nfunc Total(x int) int { return x + 1 }\n",
				"cart_test.go": "package cart\nimport \"fmt\"\nfunc ExampleTotal() {\n\tfmt.Println(Total(1))\n\t// Output:\n\t// 2\n}\n",
			},
			want: false,
		},
		{
			name: "rust quickcheck returning bool clears T702",
			files: map[string]string{
				"lib.rs": "pub fn total(x: i32) -> i32 { x + 1 }\n#[quickcheck]\nfn prop_total(x: i32) -> bool { total(x) > x }\n",
			},
			want: false,
		},
		{
			name: "ts expect-type test clears T702",
			files: map[string]string{
				"cart.ts":      "export function total(x: number) { return x + 1; }\n",
				"cart.test.ts": "import { expectTypeOf } from 'vitest';\nimport { total } from './cart';\ntest('type', () => {\n  expectTypeOf(total(1)).toBeNumber();\n});\n",
			},
			want: false,
		},
		{
			name: "cpp gmock EXPECT_CALL clears T702",
			files: map[string]string{
				"cart.h":        "int total(int x) { return x + 1; }\n",
				"cart_test.cpp": "#include <gmock/gmock.h>\n#include \"cart.h\"\nTEST(CartSuite, Call) { EXPECT_CALL(svc, Run(1)).Times(1); total(1); }\n",
			},
			want: false,
		},
		{
			name: "swift XCTAssertNoThrow clears T702",
			files: map[string]string{
				"Cart.swift":      "func total(_ x: Int) -> Int { return x + 1 }\n",
				"CartTests.swift": "import XCTest\nclass CartTests: XCTestCase {\n  func testTotal() {\n    XCTAssertNoThrow(total(1))\n  }\n}\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, "T702"); got != tc.want {
				t.Fatalf("hasRule(T702) = %v, want %v (groups=%d, warnings=%v)", got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
