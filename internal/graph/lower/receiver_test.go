package lower_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestClassReceiverFacts(t *testing.T) {
	read := func(padding, initial, argument string) *graph.Test {
		t.Helper()
		src := `from external import mutate

class TestBox:
    # ` + padding + `
    def setup_method(box):
        box.size = ` + initial + `

    def test_size(this):
        mutate(` + argument + `)
        assert this.size == 5
`
		tests := lowerSource(t, map[string]string{"test_box.py": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests", len(tests))
		}
		return tests[0]
	}
	rawBytes := func(test *graph.Test) int {
		n := 0
		for _, v := range test.Values {
			n += len(v.Raw)
		}
		return n
	}
	plain := read("", "5", "this")
	padded := read(strings.Repeat("x", 32<<10), "5", "this")
	if a, b := rawBytes(plain), rawBytes(padded); a != b || !graph.SameFacts(plain, padded) {
		t.Fatalf("unrelated class text changed receiver facts (raw bytes %d to %d)", a, b)
	}
	if graph.SameFacts(plain, read("", "6", "this")) {
		t.Fatal("setup changed the value before the possible write")
	}
	class := read("", "5", "TestBox")
	if graph.SameFacts(plain, class) {
		t.Fatal("class and instance confused")
	}
	lost := func(test *graph.Test) bool {
		for _, v := range test.Values {
			if v.Unknown && v.PossibleWriter != nil && v.Was != nil && v.Was.Raw == "5" {
				return true
			}
		}
		return false
	}
	if !lost(plain) || lost(class) {
		t.Fatal("only passing the instance can expose its stored value")
	}
}

func TestClassInstanceAnchor(t *testing.T) {
	const prefix = `class TestBox:
    def setup_method(box):
        box.size = 5
        assert box

    def teardown_method(box):
        assert box

`
	const sibling = `
    def unrelated(other):
        return 1
`
	for _, tc := range []struct{ method, receiver string }{
		{"    def test_size(this): assert this.size == 5", "this"},
		{"    @staticmethod\n    def test_size(tmp_path): assert tmp_path", ""},
	} {
		read := func(src string) *graph.Test {
			t.Helper()
			tests := lowerSource(t, map[string]string{"test_box.py": src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests for %s", len(tests), tc.method)
			}
			return tests[0]
		}
		src := prefix + tc.method + "\n"
		before, after := read(src), read(src+sibling)
		if !graph.SameFacts(before, after) || !graph.SameFacts(after, before) {
			t.Errorf("unrelated method changed facts for %s", tc.method)
		}
		changed := read(strings.Replace(src, "box.size = 5", "box.size = 6", 1))
		if graph.SameFacts(before, changed) || graph.SameFacts(changed, before) {
			t.Errorf("setup edit disappeared for %s", tc.method)
		}
		checks := before.Checks
		if len(checks) != 3 || len(checks[0].Operands) != 1 || len(checks[2].Operands) != 1 {
			t.Fatalf("missing hook checks for %s: %+v", tc.method, checks)
		}
		instance := checks[0].Operands[0]
		if instance == nil || checks[2].Operands[0] != instance {
			t.Fatalf("hooks do not share an instance for %s", tc.method)
		}
		at := instance.Span
		if tc.receiver == "" {
			if at != before.Span {
				t.Errorf("static test acquired a receiver: %+v", at)
			}
		} else if src[at.Start:at.End] != tc.receiver {
			t.Errorf("instance outside receiver parameter: %+v", at)
		}
	}
}
