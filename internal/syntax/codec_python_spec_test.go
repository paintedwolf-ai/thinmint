package syntax

import (
	"slices"
	"strings"
	"testing"
)

func TestPythonFormatSpecEscapes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src   string
		want        []string
		complete    bool
		forbid      string
		requireHole string
		checkSpan   bool
	}{
		{"nonraw_rn", "x = f\"\"\"{v:a\\r\\nb}\"\"\"\n", []string{"a\r\nb"}, true, "", "", true},
		{"nonraw_hex_u_oct", "x = f\"\"\"{v:\\x41\\u0042\\103}\"\"\"\n", []string{"ABC"}, true, "", "", true},
		{"nonraw_cap_u_nonbmp", "x = f\"\"\"{v:\\U0001F600}\"\"\"\n", []string{"😀"}, true, "", "", true},
		{"raw_cap_u_nonbmp", "x = rf\"\"\"{v:\\U0001F600}\"\"\"\n", []string{`\U0001F600`}, true, "", "", true},
		{"nonraw_unknown_rune", "x = f\"\"\"{v:a\\qb\\é}\"\"\"\n", []string{`a\qb\é`}, true, "", "", true},
		{"nonraw_linecont_crlf", "x = f\"\"\"{v:a\\\r\nb}\"\"\"\n", []string{"ab"}, true, "", "", true},
		{"nonraw_mixed_r_crlf", "x = f\"\"\"{v:a\\r\r\nb}\"\"\"\n", []string{"a\r\nb"}, true, "", "", true},
		{"nonraw_nested", "x = f\"\"\"{v:a\\r\r\n{w:c\\td}\r\nb}\"\"\"\n", []string{"a\r\n", "c\td", "\nb"}, true, "", "w", true},
		{"raw_nested", "x = rf\"\"\"{v:a\\r\r\n{w:c\\td}\r\nb}\"\"\"\n", []string{"a\\r\n", `c\td`, "\nb"}, true, "", "w", true},
		{"nonraw_inside_raw", "x = rf\"\"\"{v:{f'{w:a\\tb}'}}\"\"\"\n", []string{"a\tb"}, true, "", "w", false},
		{"raw_linecont_crlf", "x = rf\"\"\"{v:a\\\r\nb}\"\"\"\n", []string{"a\\\nb"}, true, "", "", true},
		{"nonraw_doubled_slash_named", "x = f\"\"\"{v:a\\\\N{SPACE}b}\"\"\"\n", []string{`a\N`, "b"}, true, "", "SPACE", true},
		{"raw_named_escape_as_hole", "x = rf\"\"\"{v:a\\N{SPACE}b}\"\"\"\n", []string{`a\N`, "b"}, true, "", "SPACE", true},
		{"nonraw_split_named", "x = f\"\"\"{v:a\\N{SPACE}b}\"\"\"\n", nil, false, "SPACE", "", true},
		{"nonraw_split_named_plus_width", "x = f\"\"\"{v:a\\N{SPACE}{width}b}\"\"\"\n", nil, false, "SPACE", "width", true},
		{"nonraw_short_hex", "x = f\"\"\"{v:a\\x4}\"\"\"\n", nil, false, "", "", true},
		{"nonraw_short_hex_plus_width", "x = f\"\"\"{v:a\\x4{width}}\"\"\"\n", nil, false, "", "width", true},
		{"nonraw_short_unicode", "x = f\"\"\"{v:a\\u00}\"\"\"\n", nil, false, "", "", true},
		{"nonraw_cap_u_out_of_range", "x = f\"\"\"{v:\\U00110000}\"\"\"\n", nil, false, "", "", true},
		{"nonraw_cap_u_short", "x = f\"\"\"{v:\\U0001F60}\"\"\"\n", nil, false, "", "", true},
		{"nonraw_lone_slash", "x = f\"\"\"{v:a\\{w}}\"\"\"\n", nil, false, "", "w", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, err := Parse("sample.py", pythonSurface(t), []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.src, err)
			}
			if losses := tree.Losses(); len(losses) != 0 {
				t.Fatalf("unexpected parse losses: %v", losses)
			}
			wantStart := strings.Index(tc.src, ":")
			var got []string
			var specSpan Span
			allComplete := true
			var wantHoleStart, wantHoleEnd int
			if tc.requireHole != "" {
				idx := strings.Index(tc.src, "{"+tc.requireHole)
				if idx < 0 {
					t.Fatalf("test fixture missing required hole %q in %q", tc.requireHole, tc.src)
				}
				wantHoleStart = idx + 1
				wantHoleEnd = wantHoleStart + len(tc.requireHole)
			}
			var specNode Node
			var findSpec func(Node)
			findSpec = func(n Node) {
				if specNode.Valid() {
					return
				}
				if n.Kind() == Conversion {
					for _, sp := range n.All(PartSpec) {
						if sp.Span().Start == wantStart {
							specNode = sp
							return
						}
					}
				}
				for _, ch := range n.Children() {
					findSpec(ch)
				}
			}
			findSpec(tree.Root())
			if !specNode.Valid() {
				t.Fatalf("missing PartSpec node starting at %d", wantStart)
			}
			specSpan = specNode.Span()
			var gotHoles [][2]int
			var walkSpec func(Node)
			walkSpec = func(n Node) {
				if n.Kind() == Literal {
					lv := n.Literal()
					allComplete = allComplete && lv.Complete
					got = append(got, lv.Value)
				}
				if tc.forbid != "" && n.Kind() == Name && n.Name() == tc.forbid {
					t.Errorf("parser-split name %q emitted as runtime substitution", tc.forbid)
				}
				if n.Kind() == Name {
					sp := n.Span()
					gotHoles = append(gotHoles, [2]int{sp.Start, sp.End})
				}
				for _, ch := range n.Children() {
					walkSpec(ch)
				}
			}
			walkSpec(specNode)
			if allComplete != tc.complete {
				t.Fatalf("complete = %v, want %v (got=%q)", allComplete, tc.complete, got)
			}
			if tc.complete && !slices.Equal(got, tc.want) {
				t.Fatalf("spec literals = %q, want %q", got, tc.want)
			}
			var wantHoles [][2]int
			if tc.requireHole != "" {
				wantHoles = [][2]int{{wantHoleStart, wantHoleEnd}}
			}
			if !slices.Equal(gotHoles, wantHoles) {
				t.Errorf("spec holes = %+v, want exact %+v", gotHoles, wantHoles)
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
