package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestBypassRequiresTwoSuccessfulAlternatives(t *testing.T) {
	files := map[string]string{
		"render.go": `package p

import (
	"errors"
	"os"
)

var want = os.Getenv("WANT")
var detail error

func render() string { return os.Getenv("OUT") }

func matches(a, b string) bool { return a == b }

func run() error {
	if os.Getenv("OUT") == "" {
		return errors.New("missing")
	}
	return nil
}
`,
		"branch_test.go": `package p; import "testing"; import "strings"
func TestCompare(t *testing.T){
 got:=render()
 if !matches(got,want){
  if detail==nil {t.Fatal()}
  t.Errorf("different")
 }
}
func TestOptional(t *testing.T){
 got:=render()
 if got!="" {
  if !matches(got,want){t.Error()}
 }
}
func TestGuard(t *testing.T){
 if err:=run();err==nil {t.Fatal()} else if !strings.Contains(err.Error(),"missing"){t.Fatal()}
}
func TestOptionalMessage(t *testing.T){
 if err:=run();err!=nil {
  if !strings.Contains(err.Error(),"missing"){t.Fatal()}
 }
}
`,
		"render.py": "def render():\n    return 'ok'\n",
		"test_rows.py": `import sys
from render import render
def test_rows():
    for row in sys.argv[1:]:
        if row:
            assert row == "ok"
def test_optional():
    actual = render()
    if actual:
        assert actual == "ok"
`,
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T621", "T622")
	want := map[string][]string{"TestOptional": {"T622"}, "TestOptionalMessage": {"T622"}, "test_rows": {"T621"}, "test_optional": {"T622"}}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			ids := want[g.Test]
			i := slices.Index(ids, f.Rule.ID)
			if i < 0 {
				t.Errorf("unexpected %s in %s", f.Rule.ID, g.Test)
				continue
			}
			want[g.Test] = slices.Delete(ids, i, i+1)
		}
	}
	for name, ids := range want {
		if len(ids) > 0 {
			t.Errorf("missing %s %v", name, ids)
		}
	}
}

func TestTF14Guards(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T622 unverified environment guard withholds",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 ambient guard calling pytest.skip clears",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os, pytest\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        pytest.skip('slow')\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 early return on a result is left to T623",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def ready():\n    return True\n\ndef work(n):\n    return n + 1\n",
				"test_g.py": "from app import ready, work\n\ndef test_prod_guard():\n    if not ready():\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if len(r.Diagnostics) != 1 || r.Diagnostics[0].Skipped || r.Diagnostics[0].Checks == 0 {
				t.Fatalf("expected an active assertion in %s: %+v", tc.name, r.Diagnostics)
			}
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
