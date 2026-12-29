package defect

import (
	"fmt"
	"runtime"
	"testing"
)

func TestDescribeRecoveredPanicNamesFileAndLine(t *testing.T) {
	t.Parallel()
	var got string
	var panicLine int
	func() {
		defer func() {
			if r := recover(); r != nil {
				got = Describe(r)
			}
		}()
		_, _, line, ok := runtime.Caller(0)
		if !ok {
			t.Fatal("runtime.Caller failed")
		}
		panicLine = line + 5
		panic("boom")
	}()
	want := fmt.Sprintf("boom (defect_test.go:%d)", panicLine)
	if got != want {
		t.Fatalf("Describe(panic) = %q, want %q", got, want)
	}
	if plain := Describe("plain"); plain != "plain" {
		t.Fatalf("Describe outside panic = %q, want %q", plain, "plain")
	}
}
