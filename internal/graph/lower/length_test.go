package lower

import "testing"

func TestSizeDispatch(t *testing.T) {
	const prod = `class Meter(list):
    def __len__(self):
        self.read = True
        return 1

class Refusal(str):
    def __len__(self):
        raise TypeError()

class Multiplier:
    def __rmul__(self, other):
        return Meter()

def measure(value: list):
    return len(value)

def nested(value):
    return measure(value)

def forward(x):
    return x

def fixed():
    return len([1])
`
	for _, tc := range []struct {
		call, name string
		builtin    bool
	}{
		{"len('x')", "len", true},
		{"len(items)", "len", true},
		{"len('x' * 1)", "len", true},
		{"len(1 * items)", "len", true},
		{"len('x' * Multiplier())", "len", false},
		{"len([x for x in items])", "len", true},
		{"len(Meter())", "len", false},
		{"len(Refusal())", "len", false},
		{"len(forward(items))", "len", true},
		{"len(forward(Meter()))", "len", false},
		{"fixed()", "fixed", true},
		{"measure(Meter())", "measure", false},
		{"nested(Meter())", "nested", false},
	} {
		t.Run(tc.call, func(t *testing.T) {
			test := lowerFiles(t, map[string]string{
				"prod.py":      prod,
				"test_size.py": "from prod import Meter, Refusal, Multiplier, measure, nested, fixed, forward\n\ndef test_size():\n    items = [1]\n    n = " + tc.call + "\n    assert n == 1\n",
			}, "test_size.py")
			op := operationNamed(t, test, tc.name)
			if op.Pure != tc.builtin || op.Total != tc.builtin || op.Summary != nil && op.Summary.Complete != tc.builtin {
				t.Errorf("pure=%t total=%t summary=%+v", op.Pure, op.Total, op.Summary)
			}
			if len(op.FailureExits)+len(op.FailureTypes) != 0 {
				t.Errorf("unexpected failure evidence: %+v", op)
			}
		})
	}
}

func TestSizeWithoutDispatch(t *testing.T) {
	test := lowerFiles(t, map[string]string{
		"prod.go":      "package demo\nfunc measure(items []int) int { return len(items) }\n",
		"size_test.go": "package demo\nimport \"testing\"\nfunc TestSize(t *testing.T){ items:=[]int{1}; if measure(items)!=len(items){ t.Fatal(items) } }\n",
	}, "size_test.go")
	for _, name := range []string{"measure", "len"} {
		op := operationNamed(t, test, name)
		if !op.Pure || !op.Total {
			t.Errorf("%s: pure=%t total=%t", name, op.Pure, op.Total)
		}
	}
}

func TestSizeDispatchCanEnterHandler(t *testing.T) {
	for value, want := range map[string]bool{"Refusal()": true, "'x'": false} {
		test := testOf(t, "py", "value = "+value+"\ntry:\n    len(value)\nexcept TypeError:\n    pass", "class Refusal(str):\n    def __len__(self):\n        raise TypeError()")
		op := operationNamed(t, test, "len")
		caught := false
		for _, path := range test.Paths {
			for _, exit := range path.Exits {
				if exit.Span == op.Span && exit.Caught && exit.Implicit && exit.Kind == byThrow {
					caught = true
				}
			}
		}
		if caught != want {
			t.Errorf("%s caught possible size failure=%v, want %v", value, caught, want)
		}
	}
}
