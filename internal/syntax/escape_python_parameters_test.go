package syntax

import "testing"

// Python parameter separators (`/`, `*`, `*args`) are retained structurally on
// Parameter nodes via by=position and by=name without adding synthetic parameters.
func TestPythonParameterSeparators(t *testing.T) {
	t.Parallel()
	type paramWant struct {
		name, by, variadic string
	}
	for name, tc := range map[string]struct {
		source   string
		want     []paramWant
		wantAnns int
	}{
		"positional and keyword separators": {
			source: "def f(a, /, b, *, c):\n    pass\n",
			want: []paramWant{
				{name: "a", by: "position"},
				{name: "b"},
				{name: "c", by: "name"},
			},
		},
		"varargs starts keyword-only": {
			source: "def g(*args, d, **kw):\n    pass\n",
			want: []paramWant{
				{name: "args", variadic: "list"},
				{name: "d", by: "name"},
				{name: "kw", variadic: "map"},
			},
		},
		"typed varargs starts keyword-only": {
			source: "def g(*args: int, d: str):\n    pass\n",
			want: []paramWant{
				{name: "args", variadic: "list"},
				{name: "d", by: "name"},
			},
		},
		"decorated keyword-only keeps annotation": {
			source: "@dec\ndef g(*, x):\n    pass\n",
			want: []paramWant{
				{name: "x", by: "name"},
			},
			wantAnns: 1,
		},
		"ordinary parameters unchanged": {
			source: "def h(x, y=1):\n    pass\n",
			want: []paramWant{
				{name: "x"},
				{name: "y"},
			},
		},
		"lambda positional and keyword separators": {
			source: "f = lambda a, /, b, *, c=1: a\n",
			want: []paramWant{
				{name: "a", by: "position"},
				{name: "b"},
				{name: "c", by: "name"},
			},
		},
		"lambda varargs starts keyword-only": {
			source: "g = lambda *args, d, **kw: d\n",
			want: []paramWant{
				{name: "args", variadic: "list"},
				{name: "d", by: "name"},
				{name: "kw", variadic: "map"},
			},
		},
		"lambda positional-only with kwargs": {
			source: "p = lambda x, /, **kw: x\n",
			want: []paramWant{
				{name: "x", by: "position"},
				{name: "kw", variadic: "map"},
			},
		},
		"lambda ordinary parameters unchanged": {
			source: "h = lambda x, y=1: x\n",
			want: []paramWant{
				{name: "x"},
				{name: "y"},
			},
		},
		"lambda without parameters": {
			source: "z = lambda: 1\n",
			want:   nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := readWith(t, "py.yaml", leastWork, tc.source)
			var fn *Draft
			each(root, func(d *Draft) {
				if (d.Kind == Function || d.Kind == Lambda) && fn == nil {
					fn = d
				}
			})
			if fn == nil {
				t.Fatalf("no function found in %q", tc.source)
			}
			if got := len(fn.Parts[PartAnnotations]); got != tc.wantAnns {
				t.Errorf("got %d annotations, want %d", got, tc.wantAnns)
			}
			params := fn.Parts[PartParameters]
			if len(params) != len(tc.want) {
				t.Fatalf("got %d parameters, want %d", len(params), len(tc.want))
			}
			for i, w := range tc.want {
				p := params[i]
				if p.Kind != Parameter {
					t.Errorf("param[%d]: kind=%v, want Parameter", i, p.Kind)
				}
				gotName := p.Attrs[AttrName]
				if gotName == "" && len(p.Parts[PartTarget]) > 0 {
					sp := p.Parts[PartTarget][0].Span
					gotName = tc.source[sp.Start:sp.End]
				}
				if gotName != w.name || p.Attrs[AttrBy] != w.by || p.Attrs[AttrVariadic] != w.variadic {
					t.Errorf("param[%d]: got name=%q by=%q variadic=%q, want name=%q by=%q variadic=%q",
						i, gotName, p.Attrs[AttrBy], p.Attrs[AttrVariadic], w.name, w.by, w.variadic)
				}
			}
		})
	}
}
