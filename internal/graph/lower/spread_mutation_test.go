package lower

import "testing"

func checkUnknownFlags(t *testing.T, source string) map[string]bool {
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
			out[v.Raw] = unknown
		}
	}
	return out
}

func TestPythonSpreadMutationProjection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		source string
		want   map[string]bool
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := checkUnknownFlags(t, tc.source)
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
}
