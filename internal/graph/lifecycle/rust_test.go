package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestRustAttributeIdentity(t *testing.T) {
	t.Parallel()
	const check = "#[test]\nfn adds() {}\n"
	const bang = "macro_rules! test { () => { 7 } }\n"
	for _, c := range []struct {
		name, source, want string
		open, expects      int
	}{
		{"standard", check + "fn test_b() {}", "adds runs", 0, 0},
		{"local bang macro", bang + check, "adds runs", 0, 0},
		{"later bang macro", check + bang, "adds runs", 0, 0},
		{"conditional attribute", bang + "#[cfg_attr(test, test)] fn adds() {}", "adds runs", 0, 0},
		{"import with bang macro", "use custom::case as test;\n" + bang + check, "", 1, 0},
		{"competing attributes", "use custom::test; use tokio::test;\n" + check, "", 1, 0},
		{"attribute arguments", "macro_rules! should_panic { () => { 1 } }\n#[should_panic(expected = \"oops\")]\n" + check, "adds runs", 0, 1},
		{"shadowed", "use custom::test;\n" + check, "", 1, 0},
		{"result", "#[test]\nfn adds() -> Result<(), String> { Ok(()) }", "adds runs", 0, 0},
		{"runtime", "#[tokio::test]\nasync fn adds() {}", "adds runs", 0, 0},
		{"unknown runtime", "#[custom::test]\nasync fn adds() {}", "", 1, 0},
		{"ignored", "#[ignore]\n" + check, "adds never", 0, 0},
		{"expected panic", "#[should_panic]\n" + check, "adds runs", 0, 1},
		{"test module", "#[cfg(test)]\nmod tests {\n" + check + "}", "tests/adds runs", 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			surface := st.Surface(t, "rs")
			tree, err := syntax.Parse("src/lib.rs", surface, []byte(c.source))
			if err != nil {
				t.Fatal(err)
			}
			if len(tree.Losses()) != 0 {
				t.Fatalf("parse losses: %v", tree.Losses())
			}
			set := frameworks.Builtin()
			scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			tests, open, err := scan.Discover(tree)
			if err != nil || summary(tests) != c.want || len(open) != c.open {
				t.Fatalf("tests %q, unclassified %v, error %v", summary(tests), open, err)
			}
			for _, test := range tests {
				if test.Result != ResultFailure || test.Lenient != nil {
					t.Errorf("result %v, lenient %v", test.Result, test.Lenient)
				}
				if len(test.Expects) != c.expects {
					t.Errorf("expected failures: got %d, want %d", len(test.Expects), c.expects)
				}
			}
		})
	}
}

func TestAttributeLookupAcrossModules(t *testing.T) {
	t.Parallel()
	scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{
		"src/lib.rs": "macro_rules! test { () => { 3 } }\nmod sample;",
		"src/sample.rs": "macro_rules! local { () => { 5 } }\n" +
			"#[test] fn explicit() {}\n#[local] fn custom() {}",
	})
	for _, tree := range trees {
		if tree.Path() != "src/sample.rs" {
			continue
		}
		tests, _, err := scan.Discover(tree)
		if err != nil || summary(tests) != "explicit runs" {
			t.Fatalf("tests %q, error %v", summary(tests), err)
		}
		fn := functionNamed(tree.Root(), "custom")
		name := fn.One(syntax.PartAnnotations).One(syntax.PartValue)
		if id := scan.program.Identity(name); id.Outcome != resolve.Unknown {
			t.Fatalf("unsupported attribute resolved as %+v", id)
		}
		return
	}
	t.Fatal("missing module")
}
