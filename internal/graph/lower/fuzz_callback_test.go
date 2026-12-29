package lower_test

import "testing"

func TestGoFuzzCallbackFatalCountsAsFailure(t *testing.T) {
	t.Parallel()
	const src = `package sample

import "testing"

func FuzzSample(f *testing.F) {
	f.Fuzz(func(t *testing.T, x int) {
		if x < 0 {
			t.Fatal(x)
		}
	})
}
`
	tests := lowerSource(t, map[string]string{"sample_test.go": src})
	var sawCheck bool
	for _, x := range tests {
		for _, ch := range x.Checks {
			if ch.Kind == "lt" || ch.Kind == "ge" || ch.Kind == "failure" {
				sawCheck = true
			}
		}
	}
	if !sawCheck {
		t.Fatalf("t.Fatal inside f.Fuzz callback did not lower to a failure check; tests=%+v", tests)
	}
}
