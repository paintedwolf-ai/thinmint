package main

import (
	"testing"
)

func TestTF09DoubleClaims(t *testing.T) {
	cases := []struct {
		name        string
		rule        string
		files       map[string]string
		want        bool
		unsupported []string
	}{
		{
			name: "T609 patch replaces subject",
			rule: "T609",
			files: map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n\ndef tax(x):\n    return x * 0.1\n",
				"test_shop.py": "from unittest.mock import patch\nimport shop\n\ndef test_subject_patched():\n    with patch('shop.price', return_value=10):\n        assert shop.price(5) == 10\n",
			},
			want: true,
		},
		{
			name: "T609 patch replaces collaborator clears",
			rule: "T609",
			files: map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n\ndef tax(x):\n    return x * 0.1\n",
				"test_shop.py": "from unittest.mock import patch\nimport shop\n\ndef test_collab_patched():\n    with patch('shop.tax', return_value=1):\n        assert shop.price(5) == 10\n",
			},
			want: false,
		},
		{
			name: "T609 unresolved patch string withholds",
			rule: "T609",
			files: map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n",
				"test_shop.py": "from unittest.mock import patch\nimport shop\n\ndef test_unknown_patch():\n    with patch('nonexistent.price', return_value=10):\n        assert shop.price(5) == 10\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			requireUnsupportedSurfaces(t, r.Run.Unsupported, tc.unsupported...)
			if len(tc.unsupported) > 0 {
				if r.Run.Tests != 0 || hasRule(r, tc.rule) {
					t.Fatalf("unsupported surface unexpectedly analyzed tests=%d rule=%s", r.Run.Tests, tc.rule)
				}
				return
			}
			if r.Run.Tests == 0 {
				t.Fatalf("supported surface discovered 0 tests (warnings=%v)", r.Run.Warnings)
			}
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
