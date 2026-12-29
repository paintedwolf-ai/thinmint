package main

import (
	"slices"
	"testing"
)

func TestCaughtAssertionVerificationBelongsToOneExit(t *testing.T) {
	t.Parallel()
	const mock = `import pytest

def test_calls(mocker):
    send = mocker.MagicMock()
    send("first")
`
	const file = "test_verify.py"
	for _, tc := range []struct {
		name, path, src string
		verifiedExit    string
		swallowed       bool
	}{
		{"verify interaction failure", file, mock + `    with pytest.raises(AssertionError):
        send.assert_has_calls([mocker.call("other")])
`, "throw", false},
		{"ignore interaction failure", file, mock + `    try:
        send.assert_has_calls([mocker.call("other")])
    except AssertionError:
        pass
`, "", true},
		{"verify and inspect", file, `import pytest

def test_message():
    with pytest.raises(AssertionError) as failure:
        assert False, "out of order"
    assert "order" in str(failure.value)
`, "throw", false},
		{"ignore one and verify another", file, `import pytest

def test_sequence():
    with pytest.raises(AssertionError):
        try:
            assert False
        except AssertionError:
            pass
        assert False
`, "throw", true},
		{"verify panic", "verify_test.go", `package queue
import (
    "testing"
    "github.com/stretchr/testify/assert"
)
func TestEmpty(t *testing.T) {
    assert.Panics(t, func() { panic("empty") })
}
`, "fail", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rep := scanBundledForCaught(t, map[string]string{tc.path: tc.src})
			requireSingleTest(t, tc.name, rep, true)
			if got := hasRule(rep, "T624"); got != tc.swallowed {
				t.Errorf("T624 = %t, want %t", got, tc.swallowed)
			}
			test := lowerSingleTest(t, tc.path, tc.src)
			for _, path := range test.Paths {
				if !test.IsPathSuccessful(path) {
					continue
				}
				var verified string
				var swallowed bool
				for _, ex := range path.Exits {
					if !ex.Caught {
						continue
					}
					if c := ex.ExpectedBy; c != nil {
						if ex.Handler != nil || c == ex.Check || c.Kind != "throws" || !slices.Contains(path.Checks, c) {
							t.Errorf("wrong verification for exit %+v by %+v", ex, c)
						}
						verified = ex.Kind
					} else if ex.Kind == "throw" && ex.Handler != nil && ex.Check != nil {
						swallowed = true
					}
				}
				if verified == tc.verifiedExit && swallowed == tc.swallowed {
					return
				}
			}
			t.Fatalf("no successful path with verified exit=%q, swallowed=%t", tc.verifiedExit, tc.swallowed)
		})
	}
}
