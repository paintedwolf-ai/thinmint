package graph

import (
	"slices"
	"testing"
)

// unmodeledReasons lowers one Python file and returns the reasons recorded for
// each test, as "name: reason".
func unmodeledReasons(t *testing.T, src string) map[string][]string {
	t.Helper()
	index := &Index{}
	if err := index.Add("test_shape.py", []byte("from prod import compute\n"+src)); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, test := range index.Lowerer(map[string]bool{"test_shape.py": true})("test_shape.py") {
		out[test.Name] = nil
		for _, use := range test.Unmodeled {
			out[test.Name] = append(out[test.Name], use.Name+": "+use.Reason)
		}
	}
	return out
}

func TestUnmodeledUsesExcludeWhatChecksEvaluate(t *testing.T) {
	got := unmodeledReasons(t, `
def verify(v):
    if v != "ok":
        raise AssertionError(v)

def test_guard():
    r = compute(1)
    if r != "ok":
        raise AssertionError(r)

def test_branch():
    r = compute(1)
    if r != "ok":
        n = 1

def test_elif():
    r = compute(1)
    if r == 1:
        n = 1
    elif r == 2:
        n = 2
    else:
        n = 3

def test_match():
    r = compute(1)
    match r:
        case "ok":
            pass
        case _:
            raise AssertionError(r)

def test_assert():
    r = compute(1)
    assert r == "ok"

def test_helper():
    r = compute(1)
    verify(r)
`)
	want := map[string][]string{
		"test_guard":  nil,
		"test_branch": {"r: " + useBranch},
		"test_elif":   {"r: " + useBranch},
		"test_match":  {"r: " + useDropped},
		"test_assert": nil,
		"test_helper": {"v: " + useBranch},
	}
	for name, reasons := range want {
		if !slices.Equal(got[name], reasons) {
			t.Errorf("%s: uses = %q, want %q", name, got[name], reasons)
		}
	}
	if len(got) != len(want) {
		t.Errorf("lowered %d tests, want %d", len(got), len(want))
	}
}
