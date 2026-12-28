package lower

import (
	"strings"
	"testing"
)

func checkUnknownFlags(t *testing.T, source string) (map[string]bool, int, int) {
	t.Helper()
	test := lowerPythonTest(t, source)
	out := make(map[string]bool, len(test.Checks))
	for _, ch := range test.Checks {
		if len(ch.Operands) > 0 && ch.Operands[0] != nil {
			v := ch.Operands[0]
			unknown := v.Unknown || v.Mutated
			if !unknown && len(v.Args) > 0 && v.Args[0] != nil {
				unknown = v.Args[0].Unknown || v.Args[0].Mutated
			}
			if _, dup := out[v.Raw]; dup {
				t.Fatalf("duplicate check expression %q", v.Raw)
			}
			out[v.Raw] = unknown
		}
	}
	return out, len(test.Checks), len(test.Unknowns)
}

func TestPythonSpreadMutationProjection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		source         string
		want           map[string]bool
		wantNoUnknowns bool
	}{
		{
			name: "nested list literal spread mutates target and preserves sibling",
			source: `def test_case():
    def mut(x):
        x.append(1)
    target = [1, 2]
    sibling = [1, 2]
    mut(*[target])
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "nested list box spread mutates target and preserves sibling",
			source: `def test_case():
    def mut(x):
        x.append(1)
    target = [1, 2]
    sibling = [1, 2]
    box = [target]
    mut(*box)
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "nested map box spread mutates target and preserves sibling",
			source: `def test_case():
    def mut(x):
        x.append(1)
    target = [1, 2]
    sibling = [1, 2]
    box = {"x": target}
    mut(**box)
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "module summary spread mutates target and preserves sibling",
			source: `def mut(x):
    x.append(1)

def test_case():
    target = [1, 2]
    sibling = [1, 2]
    mut(*[target])
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "read-only callee preserves spread target and sibling",
			source: `def test_case():
    def ro(x):
        return len(x)
    target = [1, 2]
    sibling = [1, 2]
    ro(*[target])
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": false, "len(sibling)": false},
		},
		{
			name: "known disjoint first parameter preserves spread second argument",
			source: `def test_case():
    def mut_first(a, b):
        a.append(1)
    target = [1, 2]
    sibling = [1, 2]
    mut_first(target, *[sibling])
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "known disjoint first parameter preserves explicit sibling when second comes from spread",
			source: `def test_case():
    def mut_second(a, b):
        b.append(1)
    sibling = [1, 2]
    target = [1, 2]
    mut_second(sibling, *[target])
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "disjoint mapping spread keys mutate only matching parameter",
			source: `def test_case():
    def mut_first(a, b):
        a.append(1)
    target = [1, 2]
    sibling = [1, 2]
    mut_first(**{"a": target}, **{"b": sibling})
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "mixed literal mapping spread conservatively projects to map entries while preserving unrelated other",
			source: `def test_case():
    def mut_first(a, b):
        a.append(1)
    target = [1, 2]
    sibling = [1, 2]
    other = [1, 2]
    mut_first(**{"a": target, "b": sibling})
    assert len(target) == 2
    assert len(sibling) == 2
    assert len(other) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": true, "len(other)": false},
		},
		{
			name: "nested positional argument after positional spread loses certainty when second parameter mutates",
			source: `def test_case():
    def mut_second(a, b):
        b.append(1)
    sibling = [1, 2]
    target = [1, 2]
    unrelated = [1, 2]
    mut_second(*[sibling], target)
    assert len(sibling) == 2
    assert len(target) == 2
    assert len(unrelated) == 2
`,
			want: map[string]bool{"len(sibling)": true, "len(target)": true, "len(unrelated)": false},
		},
		{
			name: "module summary positional argument after positional spread loses certainty when second parameter mutates",
			source: `def mut_second(a, b):
    b.append(1)

def test_case():
    sibling = [1, 2]
    target = [1, 2]
    unrelated = [1, 2]
    mut_second(*[sibling], target)
    assert len(sibling) == 2
    assert len(target) == 2
    assert len(unrelated) == 2
`,
			want: map[string]bool{"len(sibling)": true, "len(target)": true, "len(unrelated)": false},
		},
		{
			name: "first parameter mutated with trailing positional after spread projects to spread and trailing positional",
			source: `def test_case():
    def mut_first(a, b):
        a.append(1)
    target = [1, 2]
    sibling = [1, 2]
    unrelated = [1, 2]
    mut_first(*[target], sibling)
    assert len(target) == 2
    assert len(sibling) == 2
    assert len(unrelated) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": true, "len(unrelated)": false},
		},
		{
			name: "first parameter mutated with trailing keyword after spread preserves keyword sibling",
			source: `def test_case():
    def mut_first(a, b):
        a.append(1)
    target = [1, 2]
    sibling = [1, 2]
    mut_first(*[target], b=sibling)
    assert len(target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{"len(target)": true, "len(sibling)": false},
		},
		{
			name: "explicit and spread mutations both project while unrelated sibling stays known",
			source: `def test_case():
    def mut_both(a, b):
        a.append(1)
        b.append(1)
    explicit = [1, 2]
    spread_target = [1, 2]
    sibling = [1, 2]
    mut_both(explicit, *[spread_target])
    assert len(explicit) == 2
    assert len(spread_target) == 2
    assert len(sibling) == 2
`,
			want: map[string]bool{
				"len(explicit)":      true,
				"len(spread_target)": true,
				"len(sibling)":       false,
			},
		},
		{
			name: "read-only helper with trailing positional after spread preserves both inputs",
			source: `def test_case():
    def ro(a, b):
        return len(a) + len(b)
    sibling = [1, 2]
    target = [1, 2]
    unrelated = [1, 2]
    ro(*[sibling], target)
    assert len(sibling) == 2
    assert len(target) == 2
    assert len(unrelated) == 2
`,
			want:           map[string]bool{"len(sibling)": false, "len(target)": false, "len(unrelated)": false},
			wantNoUnknowns: true,
		},
		{
			name: "trailing positional after spread binds second parameter directly inside helper",
			source: `def test_case():
    def check_second(a, b):
        assert len(b) == 2
    sibling = [1]
    target = [1, 2]
    check_second(*[sibling], target)
`,
			want:           map[string]bool{"len(b)": false},
			wantNoUnknowns: true,
		},
		{
			name: "positional-only and keyword-only with trailing positional after spread",
			source: `def test_case():
    def check_mixed(a, /, b, *, flag=False):
        assert len(b) == 2
    sibling = [1]
    target = [1, 2]
    check_mixed(*[sibling], target, flag=True)
`,
			want:           map[string]bool{"len(b)": false},
			wantNoUnknowns: true,
		},
		{
			name: "variadic star args accepts trailing positional after spread",
			source: `def test_case():
    def collect(a, *rest):
        return len(rest)
    sibling = [1, 2]
    target = [1, 2]
    collect(*[sibling], target)
    assert len(sibling) == 2
    assert len(target) == 2
`,
			want:           map[string]bool{"len(sibling)": false, "len(target)": false},
			wantNoUnknowns: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, checks, unknowns := checkUnknownFlags(t, tc.source)
			if checks != len(tc.want) {
				t.Fatalf("checks=%d, want %d (got=%v)", checks, len(tc.want), got)
			}
			if tc.wantNoUnknowns && unknowns != 0 {
				t.Fatalf("unexpected lowering unknowns=%d", unknowns)
			}
			for raw, wantUnknown := range tc.want {
				gotUnknown, ok := got[raw]
				if !ok {
					t.Fatalf("missing check for %q in %v", raw, got)
				}
				if gotUnknown != wantUnknown {
					t.Errorf("%s: unknown=%t, want %t", raw, gotUnknown, wantUnknown)
				}
			}
		})
	}

	t.Run("trailing positional overflow rejects helper entry", func(t *testing.T) {
		t.Parallel()
		test := lowerPythonTest(t, `def test_case():
    def check_second(a, b):
        assert len(b) == 2
    sibling = [1]
    target = [1, 2]
    check_second(*[sibling, target], target)
`)
		if len(test.Checks) != 0 {
			t.Fatalf("expected overflow call not to enter helper, got %d checks", len(test.Checks))
		}
		if len(test.Unknowns) == 0 {
			t.Fatal("expected call unknown for arity overflow")
		}
	})

	t.Run("deeply nested map spread stays bounded", func(t *testing.T) {
		t.Parallel()
		// 40 nested mapping spreads exceed maxDepth=32 and fall back cleanly.
		const depth = 40
		nested := strings.Repeat("{**", depth) + `{"a": 1}` + strings.Repeat("}", depth)
		source := "def test_case():\n    def f(a):\n        return len(a)\n    target = [1, 2]\n    f(**" + nested + ")\n    assert len(target) == 2\n"
		test := lowerPythonTest(t, source)
		if len(test.Checks) != 1 {
			t.Fatalf("checks=%d, want 1", len(test.Checks))
		}
	})
}
