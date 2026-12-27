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
