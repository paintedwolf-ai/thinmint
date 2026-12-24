package lower

import "testing"

func TestIteratorDispatch(t *testing.T) {
	const prod = `class Bound:
    def __index__(self):
        raise TypeError()

class Items(list):
    def __len__(self):
        raise TypeError()
`
	for _, tc := range []struct {
		call, name string
		builtin    bool
	}{
		{"range(len(items))", "range", true},
		{"range(len(Items()))", "range", true},
		{"range(len(Items()))", "len", false},
		{"range(0, n)", "range", true},
		{"range(0, Bound())", "range", false},
		{"enumerate(items, n)", "enumerate", true},
		{"enumerate(items, start=Bound())", "enumerate", false},
		{"reversed(items)", "reversed", true},
		{"reversed(Items())", "reversed", false},
	} {
		t.Run(tc.name+" "+tc.call, func(t *testing.T) {
			test := testOf(t, "py", "items = [1]\nn = 2\ntry:\n    "+tc.call+"\nexcept TypeError:\n    pass", prod)
			op := operationNamed(t, test, tc.name)
			if op.Pure != tc.builtin || op.Total != tc.builtin {
				t.Errorf("pure=%t total=%t, want both %t", op.Pure, op.Total, tc.builtin)
			}
		})
	}
}
