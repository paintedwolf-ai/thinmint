package conformance_test

import "testing"

// Through the common frontend, T405 stays unknown for bare truthiness on an
// unknown-domain Hypothesis parameter, clears on a proven relational check,
// and matches on a constant true assertion.
func TestHypothesisT405Outcomes(t *testing.T) {
	t.Parallel()
	plan := *pairPlan(t)
	const head = "from hypothesis import given, strategies as st\n\n"
	for name, tc := range map[string]struct {
		body, want string
	}{
		"bare truthiness on generated input stays unknown": {
			body: "@given(st.booleans())\ndef test_a(x):\n    assert x\n",
			want: "unknown",
		},
		"relational check on generated input clears": {
			body: "@given(st.integers())\ndef test_a(x):\n    assert x > 0\n",
			want: "clear",
		},
		"named keyword-only relational check clears": {
			body: "@given(x=st.integers())\ndef test_a(*, x):\n    assert x > 0\n",
			want: "clear",
		},
		"constant true assertion matches": {
			body: "@given(st.integers())\ndef test_a(x):\n    assert True\n",
			want: "match",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := pair{Surface: "py", Rule: "T405"}
			c := pairCase{
				Expect: []string{tc.want},
				files:  map[string]string{"test_a.py": head + tc.body},
			}
			got, detail, _ := answer(plan, p, &c)
			if got != tc.want {
				t.Errorf("got %q (detail=%q), want %q", got, detail, tc.want)
			}
		})
	}
}
