package syntax

import (
	"slices"
	"strings"
	"testing"
)

func TestPythonFormatSpecEscapes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src string
		want      []string
		complete  bool
		forbid    string
		checkSpan bool
	}{
		{"nonraw_rn", "x = f\"\"\"{v:a\\r\\nb}\"\"\"\n", []string{"a\r\nb"}, true, "", true},
		{"nonraw_hex_u_oct", "x = f\"\"\"{v:\\x41\\u0042\\103}\"\"\"\n", []string{"ABC"}, true, "", true},
		{"nonraw_unknown_rune", "x = f\"\"\"{v:a\\qb\\é}\"\"\"\n", []string{`a\qb\é`}, true, "", true},
		{"nonraw_linecont_crlf", "x = f\"\"\"{v:a\\\r\nb}\"\"\"\n", []string{"ab"}, true, "", true},
		{"nonraw_mixed_r_crlf", "x = f\"\"\"{v:a\\r\r\nb}\"\"\"\n", []string{"a\r\nb"}, true, "", true},
		{"nonraw_nested", "x = f\"\"\"{v:a\\r\r\n{w:c\\td}\r\nb}\"\"\"\n", []string{"a\r\n", "c\td", "\nb"}, true, "", true},
		{"raw_nested", "x = rf\"\"\"{v:a\\r\r\n{w:c\\td}\r\nb}\"\"\"\n", []string{"a\\r\n", `c\td`, "\nb"}, true, "", true},
		{"nonraw_inside_raw", "x = rf\"\"\"{v:{f'{w:a\\tb}'}}\"\"\"\n", []string{"a\tb"}, true, "", false},
		{"raw_linecont_crlf", "x = rf\"\"\"{v:a\\\r\nb}\"\"\"\n", []string{"a\\\nb"}, true, "", true},
		{"nonraw_split_named", "x = f\"\"\"{v:a\\N{SPACE}b}\"\"\"\n", nil, false, "SPACE", true},
		{"nonraw_short_hex", "x = f\"\"\"{v:a\\x4}\"\"\"\n", nil, false, "", true},
		{"nonraw_short_unicode", "x = f\"\"\"{v:a\\u00}\"\"\"\n", nil, false, "", true},
		{"nonraw_lone_slash", "x = f\"\"\"{v:a\\{w}}\"\"\"\n", nil, false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, err := Parse("sample.py", pythonSurface(t), []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.src, err)
			}
			wantStart := strings.Index(tc.src, ":")
			var got []string
			var specSpan Span
			allComplete := true
			var walk func(Node)
			walk = func(n Node) {
				if n.Span().Start == wantStart && specSpan.End == 0 {
					specSpan = n.Span()
				}
				if n.Kind() == Literal {
					lv := n.Literal()
					allComplete = allComplete && lv.Complete
					got = append(got, lv.Value)
				}
				if tc.forbid != "" && n.Kind() == Name && n.Name() == tc.forbid {
					t.Errorf("parser-split name %q emitted as runtime substitution", tc.forbid)
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(tree.Root())
			if allComplete != tc.complete {
				t.Fatalf("complete = %v, want %v (got=%q)", allComplete, tc.complete, got)
			}
			if tc.complete && !slices.Equal(got, tc.want) {
				t.Fatalf("spec literals = %q, want %q", got, tc.want)
			}
			if tc.checkSpan {
				wantEnd := strings.LastIndex(tc.src, "}")
				if specSpan.Start != wantStart || specSpan.End != wantEnd {
					t.Fatalf("spec span %d..%d (%q), want %d..%d (%q)",
						specSpan.Start, specSpan.End, tc.src[specSpan.Start:specSpan.End], wantStart, wantEnd, tc.src[wantStart:wantEnd])
				}
			}
		})
	}
}
