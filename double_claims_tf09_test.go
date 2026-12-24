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
			name: "T608 unconfigured MagicMock call",
			rule: "T608",
			files: map[string]string{
				"test_m.py": "from unittest.mock import MagicMock\n\ndef test_unconfigured():\n    cart = MagicMock()\n    assert cart.total()\n",
			},
			want: true,
		},
		{
			name: "T608 configured return_value clears",
			rule: "T608",
			files: map[string]string{
				"test_m.py": "from unittest.mock import MagicMock\n\ndef test_configured():\n    cart = MagicMock()\n    cart.total.return_value = 5\n    assert cart.total() == 5\n",
			},
			want: false,
		},
		{
			name: "T608 fixture double withholds",
			rule: "T608",
			files: map[string]string{
				"test_m.py": "def test_fixture(cart):\n    assert cart.total()\n",
			},
			want: false,
		},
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
		{
			name: "T610 python ANY wildcards only",
			rule: "T610",
			files: map[string]string{
				"test_w.py": "from unittest.mock import MagicMock, ANY\n\ndef test_any():\n    store = MagicMock()\n    store.put('a', 1)\n    store.put.assert_called_once_with(ANY, ANY)\n",
			},
			want: true,
		},
		{
			name: "T610 python one concrete arg clears",
			rule: "T610",
			files: map[string]string{
				"test_w.py": "from unittest.mock import MagicMock, ANY\n\ndef test_concrete():\n    store = MagicMock()\n    store.put('a', 1)\n    store.put.assert_called_once_with(ANY, 1)\n",
			},
			want: false,
		},
		{
			name: "T610 ts expect.anything() only",
			rule: "T610",
			files: map[string]string{
				"w.test.ts": "test('wild', () => {\n  const fn = jest.fn();\n  fn(1);\n  expect(fn).toHaveBeenCalledWith(expect.anything());\n});\n",
			},
			want:        true,
			unsupported: []string{"ts"},
		},
		{
			name: "T610 ts concrete arg clears",
			rule: "T610",
			files: map[string]string{
				"w.test.ts": "test('concrete', () => {\n  const fn = jest.fn();\n  fn(1);\n  expect(fn).toHaveBeenCalledWith(1);\n});\n",
			},
			want:        false,
			unsupported: []string{"ts"},
		},
		{
			name: "T608 python Mock with side_effect and call_count clears",
			rule: "T608",
			files: map[string]string{
				"app.py":      "def run(fn):\n    return fn()\n",
				"test_app.py": "from unittest.mock import Mock\nfrom app import run\n\ndef test_configured():\n    cb = Mock(side_effect=[1, 2])\n    assert run(cb) == 1\n    assert cb.call_count == 1\n",
			},
			want: false,
		},
		{
			name: "T608 python Mock with attribute kwarg clears",
			rule: "T608",
			files: map[string]string{
				"app.py":      "def read(resp):\n    return resp.status\n",
				"test_app.py": "from unittest.mock import MagicMock\nfrom app import read\n\ndef test_attr_kwarg():\n    resp = MagicMock(status=200)\n    assert resp.status == 200\n    assert read(resp) == 200\n",
			},
			want: false,
		},
		{
			name: "T608 python unconfigured MagicMock attribute still flags",
			rule: "T608",
			files: map[string]string{
				"test_app.py": "from unittest.mock import MagicMock\n\ndef test_unconfigured():\n    resp = MagicMock()\n    assert resp.status\n",
			},
			want: true,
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
