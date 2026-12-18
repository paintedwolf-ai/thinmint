package main

import (
	"testing"
)

func TestTF10ExpectedFailure(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T626 pytest.raises(Exception) with competing argument call reports",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(make_item(), -1)\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) with resolved callee having two failure exits reports",
			rule: "T626",
			files: map[string]string{
				"app.py":     "def work(x):\n    if x < 0:\n        raise ValueError('neg')\n    if x == 0:\n        raise KeyError('zero')\n    return x\n",
				"test_ef.py": "import pytest\nfrom app import work\n\ndef test_broad():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: true,
		},
		{
			name: "T626 pytest.raises(Exception) single opaque call withholds",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single_opaque():\n    with pytest.raises(Exception):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(ValueError) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_narrow():\n    with pytest.raises(ValueError):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception, match=...) clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_match():\n    with pytest.raises(Exception, match='bad'):\n        work(-1)\n",
			},
			want: false,
		},
		{
			name: "T626 pytest.raises(Exception) as exc with later check clears",
			rule: "T626",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_checked_exc():\n    with pytest.raises(Exception) as exc:\n        work(-1)\n    assert 'bad' in str(exc.value)\n",
			},
			want: false,
		},
		{
			name: "T626 bare toThrow() with competing call reports",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('broad', () => {\n  expect(() => work(makeItem(), -1)).toThrow();\n});\n",
			},
			want: true,
		},
		{
			name: "T626 bare toThrow() single opaque call withholds",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('single opaque', () => {\n  expect(() => work(-1)).toThrow();\n});\n",
			},
			want: false,
		},
		{
			name: "T626 toThrow(Error) with two calls reports",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('broad err', () => {\n  expect(() => { prep(); work(-1); }).toThrow(Error);\n});\n",
			},
			want: true,
		},
		{
			name: "T626 toThrow(/bad/) clears",
			rule: "T626",
			files: map[string]string{
				"ef.test.ts": "test('pattern', () => {\n  expect(() => work(-1)).toThrow(/bad/);\n});\n",
			},
			want: false,
		},
		{
			name: "T626 rust #[should_panic] with competing call reports",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic]\nfn broad() { prep(); work(-1); }\n",
			},
			want: true,
		},
		{
			name: "T626 rust #[should_panic] single opaque call withholds",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic]\nfn single_opaque() { work(-1); }\n",
			},
			want: false,
		},
		{
			name: "T626 rust #[should_panic(expected = ...)] clears",
			rule: "T626",
			files: map[string]string{
				"lib.rs": "#[test]\n#[should_panic(expected = \"bad\")]\nfn narrow() { work(-1); }\n",
			},
			want: false,
		},
		{
			name: "T627 raises block with parse then subject reports",
			rule: "T627",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_multi():\n    with pytest.raises(ValueError):\n        cfg = parse_cfg('x')\n        work(cfg)\n",
			},
			want: true,
		},
		{
			name: "T627 raises block with single call clears",
			rule: "T627",
			files: map[string]string{
				"test_ef.py": "import pytest\n\ndef test_single():\n    cfg = parse_cfg('x')\n    with pytest.raises(ValueError):\n        work(cfg)\n",
			},
			want: false,
		},
		{
			name: "T628 try/catch checks only in catch reports",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('catch only', () => {\n  try {\n    parse('{');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: true,
		},
		{
			name: "T628 try/catch with expect.assertions(1) clears",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('counted', () => {\n  expect.assertions(1);\n  try {\n    parse('{');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: false,
		},
		{
			name: "T628 try/catch with throw after guarded call clears",
			rule: "T628",
			files: map[string]string{
				"ef.test.ts": "test('fail after', () => {\n  try {\n    parse('{');\n    throw new Error('expected failure');\n  } catch (e) {\n    expect(e).toBeInstanceOf(SyntaxError);\n  }\n});\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
