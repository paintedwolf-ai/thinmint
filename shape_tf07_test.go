package main

import (
	"testing"
)

func TestTF07StrongestWeakT703(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python cardinality-only check reports T703",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_len():\n    assert len(normalize(['B', 'a'])) == 2\n",
			},
			want: true,
		},
		{
			name: "python unresolved element method in producer withholds T703",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_len():\n    assert len(normalize(['B', 'a'])) == 2\n",
			},
			want: false,
		},
		{
			name: "python type-only check reports T703",
			files: map[string]string{
				"price.py":      "def price(amount, rate):\n    return amount * (1.0 + rate)\n",
				"test_price.py": "from price import price\n\ndef test_type():\n    assert isinstance(price(100, 0.2), float)\n",
			},
			want: true,
		},
		{
			name: "python presence-only check reports T703",
			files: map[string]string{
				"price.py":      "def price(amount, rate):\n    return amount * (1.0 + rate)\n",
				"test_price.py": "from price import price\n\ndef test_present():\n    assert price(100, 0.2) is not None\n",
			},
			want: true,
		},
		{
			name: "python exact check alongside len clears T703",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_exact():\n    got = normalize(['B', 'a'])\n    assert len(got) == 2\n    assert got == ['b', 'a']\n",
			},
			want: false,
		},
		{
			name: "python result reaching unknown call withholds T703",
			files: map[string]string{
				"norm.py":      "def normalize(xs):\n    return [x.lower() for x in xs]\n",
				"test_norm.py": "from norm import normalize\n\ndef test_unknown():\n    got = normalize(['B', 'a'])\n    assert len(got) == 2\n    verify_extern(got)\n",
			},
			want: false,
		},
		{
			name: "go error result presence check clears T703",
			files: map[string]string{
				"parse.go":      "package p\nimport \"errors\"\nfunc Parse(s string) (int, error) { return 0, errors.New(s) }\n",
				"parse_test.go": "package p\nimport \"testing\"\nfunc TestErr(t *testing.T) {\n\t_, err := Parse(\"bad\")\n\tif err == nil { t.Fatal() }\n}\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, "T703"); got != tc.want {
				t.Fatalf("hasRule(T703) = %v, want %v (groups=%d, warnings=%v)", got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}

func TestLengthBoundObservation(t *testing.T) {
	files := map[string]string{
		"lib.go": "package p\nfunc render(n int) string {return \"ab\"}\n",
		"lib.py": "def render(n): return 'ab'\n",
		"lib_test.go": `package p
import "testing"
func TestLeft(t *testing.T){x:=render(1);if !(0<len(x)){t.Fatal()}}
func TestRight(t *testing.T){x:=render(1);if !(len(x)>0){t.Fatal()}}
func TestExact(t *testing.T){x:=render(1);if !(0<len(x)){t.Fatal()};if x!="ab"{t.Fatal()}}`,
		"test_lib.py": `from lib import render
def test_left():
    x=render(1)
    assert 0<len(x)
def test_right():
    x=render(1)
    assert len(x)>0
def test_exact():
    x=render(1)
    assert 0<len(x)
    assert x=="ab"
`,
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T703")
	want := map[string]bool{"TestLeft": true, "TestRight": true, "test_left": true, "test_right": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] || f.Witness == nil || !f.Witness.Validated || f.Witness.ValidatedValue == "" || f.Witness.ValidatedValue == "ab" {
				t.Errorf("%s: unexpected cardinality claim %+v", g.Test, f.Witness)
			}
			delete(want, g.Test)
		}
	}
	if r.Run.Tests != 6 || len(want) > 0 {
		t.Fatalf("read %d tests, missing cardinality claims %v", r.Run.Tests, want)
	}
}
