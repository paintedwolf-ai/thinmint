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
	check := declarationCheck(t)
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
		check(tc.source, tc.want, tc.open)
	}
}

func TestConditionalAttributeTargets(t *testing.T) {
	check := declarationCheck(t)
	const mark = `#[cfg_attr(feature = "extra", derive(Debug), metadata(tag))] `
	check(`#[derive(Debug)] #[metadata(tag)] struct Record;`, "", false)
	check(mark+"struct Record;", "", false)
	check(mark+"enum Choice { First, Second }", "", false)
	check(`#[cfg_attr(test, cfg_attr(feature = "extra", derive(Debug)))] union Data { value: u32 }`, "", false)
	check(`#[cfg_attr(feature = "extra", metadata(tag))]`, "", true)
	check(`#[cfg_attr(feature = "extra", metadata(tag), test)]`, "", true)
	check(`#[cfg_attr(feature = "extra", metadata(tag))] #[test]`, "example unknown", false)
	check(`#[cfg_attr(feature = "extra", path = "case.rs")] mod cases;`, "", true)
	check(`#[cfg_attr(feature = "extra", cfg(unix))] struct Record;`, "", true)
}

func TestInertAnnotations(t *testing.T) {
	check := declarationCheck(t)
	for _, attribute := range []string{"inline", "cold", "track_caller", "must_use", "allow(unused)", "deprecated", "doc(hidden)"} {
		mark := "#[" + attribute + "] "
		check(mark, "", false)
		check(mark+"#[test]", "example runs", false)
		check(mark+"#[custom]", "", true)
		check("#[custom] "+mark, "", true)
	}
	check("#[test] #[inline(always)] #[ignore]", "example never", false)
	check("#[test] #[custom] #[inline]", "example unknown", false)
	check("#[external::inline] #[test]", "example unknown", false)
	check("use other::inline; #[inline] #[test]", "example unknown", false)
	check("use other::track_caller; #[track_caller] #[test]", "example unknown", false)
	check(`#[cfg_attr(feature = "extra", track_caller)] #[test]`, "example runs", false)
	check("use other::*; #[doc(hidden)] #[test]", "example unknown", false)
	check("use other::*; enum Case { #[doc(hidden)] Value(i32) }", "", false)
	check("use other::test; #[test] #[inline]", "", false)
	check("#[cfg_attr(test, test)] #[inline]", "example runs", false)
	check(`#[cfg_attr(feature = "fast", inline)] #[test]`, "example runs", false)
	check(`#[cfg_attr(feature = "fast", inline, ignore)] #[test]`, "example unknown", false)
}

func declarationCheck(t *testing.T) func(string, string, bool) {
	surf := st.Surface(t, "rs")
	set := frameworks.Builtin()
	return func(prefix, want string, possible bool) {
		t.Helper()
		tree, err := syntax.Parse("src/lib.rs", surf, []byte(prefix+" fn example() {}"))
		if err != nil || len(tree.Losses()) != 0 {
			t.Fatalf("%s: parse: %v", prefix, err)
		}
		support := map[string][]byte{"Cargo.toml": []byte("[package]\nname='sample'\nedition='2021'")}
		scan := New(resolve.New([]*syntax.Tree{tree}, support, set, nil), set, support)
		tests, gaps, err := scan.Discover(tree)
		open := slices.ContainsFunc(gaps, func(u Unclassified) bool { return !u.Settled() })
		if err != nil || under(tests) != want || open != possible {
			t.Errorf("%s: tests %q open %v error %v, want %q open %v", prefix, under(tests), open, err, want, possible)
		}
		if want == "" {
			isTest, known := scan.TestCode(functionNamed(tree.Root(), "example"))
			if isTest || known == possible {
				t.Errorf("%s: test code %t known %t", prefix, isTest, known)
			}
		}
	}
}

func TestBuildFlagsIgnoreSourceConstants(t *testing.T) {
	check := declarationCheck(t)
	for _, value := range []string{"true", "false"} {
		prefix := "const SWITCH: bool = " + value + "; "
		check(prefix+"#[cfg(SWITCH)] #[test]", "example when", false)
		check(prefix+"#[cfg(all(test, not(SWITCH)))] #[test]", "example when", false)
		check(prefix+"#[cfg(any(test, SWITCH))] #[test]", "example runs", false)
		check(prefix+"#[cfg(all(not(test), SWITCH))] #[test]", "example never", false)
		check(prefix+"#[cfg_attr(SWITCH, test)]", "", true)
		for _, c := range []struct{ tag, want string }{
			{"integration", "when"},
			{"!integration && !ignore", "when"},
			{"ignore || integration", "when"},
			{"!ignore || integration", "runs"},
			{"ignore && integration", "never"},
		} {
			src := "//go:build " + c.tag + "\n\npackage shop\nimport \"testing\"\nconst integration = " + value + "\nfunc TestPrice(t *testing.T) {}"
			tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": src})
			if got := under(tests); got != "TestPrice "+c.want {
				t.Errorf("build %s with integration=%s: %s, want %s", c.tag, value, got, c.want)
			}
		}
	}
}
