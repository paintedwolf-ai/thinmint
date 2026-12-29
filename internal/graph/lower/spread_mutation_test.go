package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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

func TestSpreadMutationAcrossExits(t *testing.T) {
	for _, tc := range []struct {
		name, body, call string
		before, after    bool
	}{
		{"fallthrough", "x[0] = 2", "put(*[box])", true, true},
		{"return", "x[0] = 2; return 1", "put(*[box])", true, true},
		{"keyword", "x[0] = 2; return 1", "put(**{'x': box})", true, true},
		{"caught", "x[0] = 2; raise ValueError()", "try: put(*[box])\n    except ValueError: pass", true, true},
		{"bound", "x[0] = 2; return 1", "put(box)", false, true},
		{"capture first", "box[0] = 1; x[0] = 2; return 1", "put(*[box])", true, true},
		{"nested spread", "box[0] = 1; x[0] = 2; return 1", "put(*[*[box]])", true, true},
		{"nested keyword", "box[0] = 1; x[0] = 2; return 1", "put(**{**{'x':box}})", true, true},
		{"slice", "box[0] = 1; x[0] = 2; return 1", "put(*[box][:])", true, true},
		{"replace wrapper entry", "args[0] = peer; box[0] = 1; x[0] = 2", "args = [box]; put(*args)", true, true},
		{"rebind parameter", "x = peer; box[0] = 1; x[0] = 1", "put(*[box])", true, false},
		{"capture first fallthrough", "box[0] = 1; x[0] = 2", "put(**{'x': box})", true, true},
		{"capture last", "x[0] = 2; box[0] = 1; return 1", "put(*[box])", true, false},
		{"capture last fallthrough", "x[0] = 2; box[0] = 1", "put(**{'x': box})", true, false},
		{"read only", "return x", "put(*[box])", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowerPythonTest(t, fmt.Sprintf(`def test_case():
    def put(x): %s
    box = [1]
    peer = [1]
    %s
    if peer[0] == 1: assert peer
    if box[0] == 1: assert box
    else: assert box[0] == 2
`, tc.body, tc.call))
			if g.Incomplete() || len(g.Checks) != 3 {
				t.Fatalf("checks=%d incomplete=%t", len(g.Checks), g.Incomplete())
			}
			var before, after bool
			for _, path := range g.Paths {
				if !slices.Contains(path.Checks, g.Checks[0]) {
					t.Fatal("an unrelated list lost its known value")
				}
				hasBefore := slices.Contains(path.Checks, g.Checks[1])
				hasAfter := slices.Contains(path.Checks, g.Checks[2])
				if hasBefore && hasAfter {
					t.Fatal("one path carried mutually exclusive if/else checks")
				}
				before = before || hasBefore
				after = after || hasAfter
			}
			if before != tc.before || after != tc.after {
				t.Errorf("branches before=%t after=%t, want %t and %t", before, after, tc.before, tc.after)
			}
		})
	}
}

func TestNestedSpreadReceiverWriteReachesLiveOccupants(t *testing.T) {
	for _, tc := range []struct {
		name, body, call, subject string
		wantIf, wantElse          bool
	}{
		{"outer element then nested write via nested list spread", "outer[0] = peer\n        x[0][0] = 2", "put(*[*[outer]])", "peer", true, true},
		{"outer element then nested write via nested dict spread", "outer[0] = peer\n        x[0][0] = 2", "put(**{**{'x': outer}})", "peer", true, true},
		{"outer element then nested write direct control", "outer[0] = peer\n        x[0][0] = 2", "put(outer)", "peer", false, true},
		{"nested write before outer replacement preserves peer", "x[0][0] = 2\n        outer[0] = peer", "put(*[*[outer]])", "peer", true, false},
		{"inner write then nested write via nested list spread", "inner[0] = 1\n        x[0][0] = 2", "put(*[*[outer]])", "inner", true, true},
		{"inner write then nested write direct control", "inner[0] = 1\n        x[0][0] = 2", "put(outer)", "inner", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowerPythonTest(t, fmt.Sprintf(`def test_case():
    def put(x):
        %s
    inner = [1]
    peer = [1]
    other = [1]
    outer = [inner]
    %s
    if other[0] == 1:
        assert other
    if %s[0] == 1:
        assert %s
    else:
        assert %s[0] == 2
`, tc.body, tc.call, tc.subject, tc.subject, tc.subject))
			if g.Incomplete() || len(g.Checks) != 3 {
				t.Fatalf("checks=%d incomplete=%t", len(g.Checks), g.Incomplete())
			}
			var gotIf, gotElse bool
			for _, path := range g.Paths {
				if !slices.Contains(path.Checks, g.Checks[0]) {
					t.Fatal("unrelated other list lost its known value")
				}
				hasIf := slices.Contains(path.Checks, g.Checks[1])
				hasElse := slices.Contains(path.Checks, g.Checks[2])
				if hasIf && hasElse {
					t.Fatal("one path carried mutually exclusive if/else checks")
				}
				gotIf = gotIf || hasIf
				gotElse = gotElse || hasElse
			}
			if gotIf != tc.wantIf || gotElse != tc.wantElse {
				t.Errorf("branches if=%t else=%t, want %t and %t", gotIf, gotElse, tc.wantIf, tc.wantElse)
			}
		})
	}

	for _, tc := range []struct {
		name, body, subject string
	}{
		{"uncertain plain argument nested write via maybe spread", "x[0][0] = 2", "inner"},
		{"uncertain plain argument outer then nested write via maybe spread", "outer[0] = peer\n        x[0][0] = 2", "peer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowerPythonTest(t, fmt.Sprintf(`def test_case(flag):
    def put(x, *rest):
        %s
    inner = [1]
    peer = [1]
    other = [1]
    outer = [inner]
    maybe = [] if flag else [[[9]]]
    put(*maybe, outer)
    if other[0] == 1:
        assert other
    if %s[0] == 1:
        assert %s
    else:
        assert %s[0] == 2
`, tc.body, tc.subject, tc.subject, tc.subject))
			if len(g.Checks) != 3 {
				t.Fatalf("checks=%d, want 3", len(g.Checks))
			}
			var gotIf, gotElse bool
			for _, path := range g.Paths {
				if !slices.Contains(path.Checks, g.Checks[0]) {
					t.Fatal("unrelated other list lost its known value")
				}
				hasIf := slices.Contains(path.Checks, g.Checks[1])
				hasElse := slices.Contains(path.Checks, g.Checks[2])
				if hasIf && hasElse {
					t.Fatal("one path carried mutually exclusive if/else checks")
				}
				gotIf = gotIf || hasIf
				gotElse = gotElse || hasElse
			}
			if !gotIf || !gotElse {
				t.Errorf("branches if=%t else=%t, want both reachable", gotIf, gotElse)
			}
		})
	}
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

	t.Run("positional limit rejects unknown spread before keyword-bound first parameter with call reason", func(t *testing.T) {
		t.Parallel()
		impossible := lowerPythonTest(t, `def test_case(xs):
    def f(a, b):
        assert len(b) == 2
    f(*xs, a=2)
`)
		if len(impossible.Checks) != 0 {
			t.Fatalf("impossible call entered helper with %d checks", len(impossible.Checks))
		}
		var callUnknowns []*graph.Unknown
		for _, u := range impossible.Unknowns {
			if u.Extent == graph.CallExtent {
				callUnknowns = append(callUnknowns, u)
			}
		}
		if len(callUnknowns) != 1 ||
			callUnknowns[0].Site.Line != 4 ||
			callUnknowns[0].Reason != "call arguments do not match parameters" {
			t.Fatalf("impossible call unknowns = %+v, want 1 CallExtent mismatch at line 4", callUnknowns)
		}

		valid := lowerPythonTest(t, `def test_case(xs):
    def f(a, b):
        assert len(b) == 2
    f(*xs, b=[1, 2])
`)
		if len(valid.Checks) != 1 || valid.Checks[0].Span.Line != 3 {
			t.Fatalf("valid reverse-keyword checks = %+v, want 1 check at line 3", valid.Checks)
		}
		for _, u := range valid.Unknowns {
			if u.Extent == graph.CallExtent {
				t.Fatalf("valid reverse-keyword emitted unexpected call unknown = %+v", u)
			}
		}
	})

	t.Run("spread depth and entry caps discriminate at exact boundaries while preserving lower bounds", func(t *testing.T) {
		t.Parallel()
		parseExpr := func(t *testing.T, expr string) syntax.Node {
			t.Helper()
			surface, _ := language.ForPath("test_caps.py")
			tree, err := syntax.Parse("test_caps.py", surface, []byte("x = "+expr+"\n"))
			if err != nil {
				t.Fatalf("parse %s: %v", expr, err)
			}
			var found syntax.Node
			var walk func(n syntax.Node)
			walk = func(n syntax.Node) {
				if found.Valid() || !n.Valid() {
					return
				}
				if n.Kind() == syntax.Collection {
					found = n
					return
				}
				for _, child := range n.Children() {
					walk(child)
				}
			}
			walk(tree.Root())
			if !found.Valid() {
				t.Fatalf("no collection node found for %s", expr)
			}
			return found
		}

		// Map spread depth boundary: 32 is complete, 33 truncates while preserving outer keys.
		mapDepth32 := strings.Repeat("{**", 32) + `{"leaf": 1}` + strings.Repeat("}", 32)
		keys32, complete32, invalid32 := mapSpreadKeys(parseExpr(t, mapDepth32))
		if !complete32 || invalid32 || len(keys32) != 1 || keys32[0] != "leaf" {
			t.Fatalf("map depth 32 = (keys=%v, complete=%t, invalid=%t), want ([leaf], true, false)", keys32, complete32, invalid32)
		}
		mapDepth33 := `{"outer": 1, **` + strings.Repeat("{**", 32) + `{"leaf": 1}` + strings.Repeat("}", 32) + `}`
		keys33, complete33, invalid33 := mapSpreadKeys(parseExpr(t, mapDepth33))
		if complete33 || invalid33 || len(keys33) != 1 || keys33[0] != "outer" {
			t.Fatalf("map depth 33 = (keys=%v, complete=%t, invalid=%t), want ([outer], false, false)", keys33, complete33, invalid33)
		}

		// Map spread entry boundary: 256 is complete, 257 truncates while preserving first 256 keys.
		var mapEntries256, mapEntries257 strings.Builder
		mapEntries256.WriteByte('{')
		mapEntries257.WriteByte('{')
		for i := range 256 {
			if i > 0 {
				mapEntries256.WriteString(", ")
				mapEntries257.WriteString(", ")
			}
			entry := fmt.Sprintf(`"k%d": %d`, i, i)
			mapEntries256.WriteString(entry)
			mapEntries257.WriteString(entry)
		}
		mapEntries256.WriteByte('}')
		mapEntries257.WriteString(`, "k256": 256}`)
		keysE256, compE256, invE256 := mapSpreadKeys(parseExpr(t, mapEntries256.String()))
		if !compE256 || invE256 || len(keysE256) != 256 {
			t.Fatalf("map entries 256 = (len=%d, complete=%t, invalid=%t), want (256, true, false)", len(keysE256), compE256, invE256)
		}
		keysE257, compE257, invE257 := mapSpreadKeys(parseExpr(t, mapEntries257.String()))
		if compE257 || invE257 || len(keysE257) != 256 {
			t.Fatalf("map entries 257 = (len=%d, complete=%t, invalid=%t), want (256, false, false)", len(keysE257), compE257, invE257)
		}

		// List spread depth boundary: 32 is exact with minLen=1, 33 is inexact while preserving outer minLen=1.
		listDepth32 := strings.Repeat("[*", 32) + "[1]" + strings.Repeat("]", 32)
		min32, exact32 := listSpreadLen(parseExpr(t, listDepth32))
		if !exact32 || min32 != 1 {
			t.Fatalf("list depth 32 = (min=%d, exact=%t), want (1, true)", min32, exact32)
		}
		listDepth33 := "[0, *" + strings.Repeat("[*", 32) + "[1]" + strings.Repeat("]", 32) + "]"
		min33, exact33 := listSpreadLen(parseExpr(t, listDepth33))
		if exact33 || min33 != 1 {
			t.Fatalf("list depth 33 = (min=%d, exact=%t), want (1, false)", min33, exact33)
		}

		// List spread entry boundary: 256 is exact (minLen=256), 257 is inexact while preserving minLen=256.
		list256 := "[" + strings.Repeat("1, ", 255) + "1]"
		minE256, exactE256 := listSpreadLen(parseExpr(t, list256))
		if !exactE256 || minE256 != 256 {
			t.Fatalf("list entries 256 = (min=%d, exact=%t), want (256, true)", minE256, exactE256)
		}
		list257 := "[" + strings.Repeat("1, ", 256) + "1]"
		minE257, exactE257 := listSpreadLen(parseExpr(t, list257))
		if exactE257 || minE257 != 256 {
			t.Fatalf("list entries 257 = (min=%d, exact=%t), want (256, false)", minE257, exactE257)
		}

		// End-to-end behavioral contrast across depth boundary:
		// depth 32 proves missing required parameter b -> call unknown; depth 33 falls back to unknown map spread -> enters helper.
		atCap := lowerPythonTest(t, "def test_case():\n    def f(a, b):\n        assert len(a) == 1\n    f(**"+strings.Repeat("{**", 32)+`{"a": [1]}`+strings.Repeat("}", 32)+")\n")
		if len(atCap.Checks) != 0 || len(atCap.Unknowns) == 0 {
			t.Fatalf("depth 32 missing required b: checks=%d unknowns=%+v, want 0 checks + call unknown", len(atCap.Checks), atCap.Unknowns)
		}
		overCap := lowerPythonTest(t, "def test_case():\n    def f(a, b):\n        assert len(a) == 1\n    f(**"+strings.Repeat("{**", 33)+`{"a": [1]}`+strings.Repeat("}", 33)+")\n")
		if len(overCap.Checks) != 1 {
			t.Fatalf("depth 33 incomplete map spread fallback: checks=%d unknowns=%+v, want 1 check", len(overCap.Checks), overCap.Unknowns)
		}
	})
}
