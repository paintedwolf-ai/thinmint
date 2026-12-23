package language

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func TestSurfaces(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for _, s := range Surfaces() {
		for _, x := range s.Extensions {
			if seen[x] != "" {
				t.Errorf("%s and %s both read %s", s.Name, seen[x], x)
			}
			seen[x] = s.Name
			if got, ok := ForPath("dir/A" + strings.ToUpper(x)); !ok || got != s {
				t.Errorf("ForPath does not find %s for %s", s.Name, x)
			}
		}
	}
	if _, ok := ForPath("Makefile"); ok {
		t.Error("a file without a known extension has a surface")
	}
}

// A surface whose names are all unknown cannot answer for any test.
func TestUnresolvedSurfaceIsUnsupported(t *testing.T) {
	t.Parallel()
	for _, s := range Surfaces() {
		if s.Unresolved != "" && s.Unsupported == "" {
			t.Errorf("%s resolves no name and does not say that it is unsupported", s.Name)
		}
	}
}

// A surface that leaves a rule out would otherwise get a value nobody chose.
func TestEveryRuleIsStated(t *testing.T) {
	t.Parallel()
	data, err := files.ReadFile("go.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if key, _, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && strings.Contains(key, ".") && key != "import.implicit" {
			_, err := Decode(docload.Source{Name: "go.yaml", Data: []byte(strings.Replace(string(data), line, "", 1))})
			if err == nil || !strings.Contains(err.Error(), "missing") {
				t.Errorf("without %s: got %v", key, err)
			}
		}
	}
}

// With two modules nothing says which one an ambient name comes from.
func TestAmbientNamesHaveOneSource(t *testing.T) {
	t.Parallel()
	data, err := files.ReadFile("go.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for modules, want := range map[string]bool{"modules: [builtin]": true, "modules: [builtin, other]": false} {
		_, err := Decode(docload.Source{Name: "go.yaml", Data: []byte(strings.Replace(string(data), "modules: [builtin]", modules, 1))})
		if (err == nil) != want {
			t.Errorf("%s: got %v", modules, err)
		}
	}
}

// A file of this shape loads, but no language can mean it.
func TestSurfaceErrors(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		data, err := files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const tree = "      builtins.BaseExceptionGroup: builtins.BaseException\n"
	for name, c := range map[string]struct{ file, old, new string }{
		"extension without a dot":     {"go.yaml", "extensions: [.go]", "extensions: [go]"},
		"extension with upper case":   {"go.yaml", "extensions: [.go]", "extensions: [.Go]"},
		"extension with two dots":     {"go.yaml", "extensions: [.go]", "extensions: [.x.go]"},
		"extension twice":             {"go.yaml", "extensions: [.go]", "extensions: [.go, .go]"},
		"choice twice":                {"go.yaml", "binding.success: [index,", "binding.success: [index, index,"},
		"unknown operator":            {"go.yaml", "operator.user: []", "operator.user: [plus]"},
		"type without values":         {"go.yaml", "builtin.bool: bool", "builtin.bool: []"},
		"member without its name":     {"rb.yaml", "by: member, member: new", "by: member"},
		"name of a member not used":   {"rb.yaml", "by: member, member: new", "by: call, member: new"},
		"unknown assertion":           {"py.yaml", "assertion: builtins.AssertionError", "assertion: builtins.AssertError"},
		"parent outside the tree":     {"py.yaml", tree, "      builtins.BaseExceptionGroup: builtins.Base\n"},
		"one parent outside the tree": {"py.yaml", tree, "      builtins.BaseExceptionGroup: [builtins.BaseException, builtins.Base]\n"},
		"no parent":                   {"py.yaml", tree, "      builtins.BaseExceptionGroup: []\n"},
		"parent twice":                {"py.yaml", tree, "      builtins.BaseExceptionGroup: [builtins.BaseException, builtins.BaseException]\n"},
		"below itself":                {"py.yaml", tree, "      builtins.BaseExceptionGroup: builtins.BaseExceptionGroup\n"},
		"cycle":                       {"py.yaml", tree, "      builtins.BaseExceptionGroup: [builtins.BaseException, builtins.ExceptionGroup]\n"},
		"root with a parent":          {"py.yaml", tree, tree + "      builtins.BaseException: builtins.Exception\n"},
	} {
		whole := read(c.file)
		if strings.Count(whole, c.old) != 1 {
			t.Fatalf("%s: the text to replace occurs %d times", name, strings.Count(whole, c.old))
		}
		if _, err := Decode(docload.Source{Name: c.file, Data: []byte(strings.Replace(whole, c.old, c.new, 1))}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A handler for either parent accepts it.
func TestFailureTypeWithTwoParents(t *testing.T) {
	t.Parallel()
	s, _ := ForPath("x.py")
	got := s.Rules.FailureTypes.Parents["builtins.ExceptionGroup"]
	if want := []string{"builtins.BaseExceptionGroup", "builtins.Exception"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
