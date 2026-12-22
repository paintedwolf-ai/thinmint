package main

import (
	"testing"
)

func TestTF14Truncation(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T638 truncating zip without strict reports",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c']):\n        assert got == want\n",
			},
			want: true,
		},
		{
			name: "T638 zip with strict=True clears",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip_strict():\n    for got, want in zip(normalize(['A']), ['a', 'b', 'c'], strict=True):\n        assert got == want\n",
			},
			want: false,
		},
		{
			name: "T638 zip with length check on dynamic side clears",
			rule: "T638",
			files: map[string]string{
				"test_z.py": "def test_zip_len():\n    got_list = normalize(['A'])\n    assert len(got_list) == 3\n    for got, want in zip(got_list, ['a', 'b', 'c']):\n        assert got == want\n",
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
