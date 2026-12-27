package lifecycle

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestConditionalAnnotations(t *testing.T) {
	surf := *st.Surface(t, "rs")
	surf.Unresolved = ""
	set := frameworks.Builtin()
	for _, tc := range []struct {
		source, want string
		open         bool
	}{
		{"#[test]", "example runs", false},
		{"#[cfg_attr(test, test)]", "example runs", false},
		{"#[cfg_attr(all(), test)]", "example runs", false},
		{"#[cfg_attr(any(), test)]", "", false},
		{"const SWITCH: bool = true; #[cfg_attr(SWITCH, test)]", "", true},
		{"#[cfg_attr(not(test), test)]", "", false},
		{"#[cfg_attr(test, test, ignore)]", "example never", false},
		{"#[test] #[cfg_attr(test, ignore)]", "example never", false},
		{"#[cfg_attr(not(test), ignore)] #[test]", "example runs", false},
		{"#[cfg_attr(test, cfg_attr(test, test))]", "example runs", false},
		{`#[cfg_attr(feature = "on", )]`, "", false},
		{`#[cfg_attr(feature = "on", test)]`, "", true},
		{`#[cfg_attr(test, cfg_attr(feature = "on", test))]`, "", true},
		{`#[cfg_attr(test, cfg_attr(feature = "on", ignore))] #[test]`, "example unknown", false},
		{`#[inline] #[cfg_attr(feature = "on", test)]`, "", true},
		{`#[cfg_attr(feature = "on", test)] #[inline]`, "", true},
		{`#[ignore] #[cfg_attr(feature = "on", test)]`, "", true},
		{`#[cfg_attr(feature = "on", ignore)] #[test]`, "example unknown", false},
		{`#[test] #[cfg_attr(feature = "on", custom)]`, "example unknown", false},
		{"use alternate::test; #[cfg_attr(test, test)]", "", false},
	} {
		t.Run(tc.source, func(t *testing.T) {
			tree, err := syntax.Parse("src/lib.rs", &surf, []byte(tc.source+" fn example() {}"))
			if err != nil || len(tree.Losses()) != 0 {
				t.Fatalf("parse: %v", err)
			}
			scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			tests, gaps, err := scan.Discover(tree)
			open := slices.ContainsFunc(gaps, func(u Unclassified) bool { return !u.Settled() })
			if err != nil || under(tests) != tc.want || open != tc.open {
				t.Errorf("tests %q open %v error %v, want %q open %v", under(tests), open, err, tc.want, tc.open)
			}
		})
	}
}
