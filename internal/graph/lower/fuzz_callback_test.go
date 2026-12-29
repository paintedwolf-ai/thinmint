package lower_test

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestGoFuzzCallbackFatalCountsAsFailure(t *testing.T) {
	t.Parallel()
	render := func(method string) string {
		return fmt.Sprintf(`package sample

import "testing"

func FuzzSample(f *testing.F) {
	f.Fuzz(func(t *testing.T, x int) {
		if x < 0 {
			t.%s(x)
		}
	})
}
`, method)
	}
	findInner := func(t *testing.T, tests []*graph.Test) *graph.Test {
		t.Helper()
		var inner *graph.Test
		for _, x := range tests {
			if x.Name == "FuzzSample" {
				continue
			}
			if inner != nil {
				t.Fatalf("expected one inner fuzz callback row, got multiple: %+v", tests)
			}
			inner = x
		}
		if inner == nil {
			t.Fatalf("missing inner fuzz callback row; tests=%+v", tests)
		}
		return inner
	}

	t.Run("Fatal", func(t *testing.T) {
		t.Parallel()
		inner := findInner(t, lowerSource(t, map[string]string{"sample_test.go": render("Fatal")}))
		if len(inner.Checks) != 1 {
			t.Fatalf("want 1 check on inner fuzz callback, got %+v", inner.Checks)
		}
		ch := inner.Checks[0]
		if ch.Kind != "lt" || !ch.Fatal {
			t.Fatalf("t.Fatal check = {Kind:%q Fatal:%v}, want {Kind:\"lt\" Fatal:true}", ch.Kind, ch.Fatal)
		}
	})

	t.Run("Error", func(t *testing.T) {
		t.Parallel()
		inner := findInner(t, lowerSource(t, map[string]string{"sample_test.go": render("Error")}))
		if len(inner.Checks) != 1 {
			t.Fatalf("want 1 check on inner fuzz callback, got %+v", inner.Checks)
		}
		ch := inner.Checks[0]
		if ch.Kind != "lt" || ch.Fatal {
			t.Fatalf("t.Error check = {Kind:%q Fatal:%v}, want {Kind:\"lt\" Fatal:false}", ch.Kind, ch.Fatal)
		}
	})

	t.Run("Log", func(t *testing.T) {
		t.Parallel()
		inner := findInner(t, lowerSource(t, map[string]string{"sample_test.go": render("Log")}))
		if len(inner.Checks) != 0 {
			t.Fatalf("t.Log must not lower to a failure check, got %+v", inner.Checks)
		}
	})
}
