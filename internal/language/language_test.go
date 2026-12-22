package language

import (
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
