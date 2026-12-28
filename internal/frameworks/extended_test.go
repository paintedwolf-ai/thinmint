package frameworks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const (
	soupChecks = "framework: soup\nsurfaces: [go]\nbind: [{import: example.com/soup}]\nnames:\n  Same: Eq\n  Eq: {effect: check, kind: equal, operands: [{expected: 0}]}\n"
	soupTests  = "framework: soup\nsurfaces: [go]\nbind: [{import: example.com/soup}]\nnames:\n  It: {registers: test, by: call, title: [{argument: 0}], body: [{argument: 1}]}\n"
	soupLike   = "framework: broth\nsurfaces: [go]\nlike: testify\nbind: [{import: example.com/broth}]\n"
)

func directory(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestExtended adds the tables of a user to those that come with thinmint.
func TestExtended(t *testing.T) {
	t.Parallel()
	dir := directory(t, map[string]string{"soup.yaml": soupChecks, "soup_tests.yaml": soupTests, "broth.yaml": soupLike})
	for name, c := range map[string]struct {
		path string
		want string
	}{
		"nothing":   {"", "testify"},
		"file":      {filepath.Join(dir, "soup.yaml"), "testify soup"},
		"directory": {dir, "testify soup soup-test broth"},
	} {
		set, err := Extended(c.path)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var got []string
		for _, row := range []struct{ is, module, member string }{
			{"testify", "github.com/stretchr/testify/assert", "Equal"},
			{"soup", "example.com/soup", "Same"},
			{"soup-test", "example.com/soup", "It"},
			{"broth", "example.com/broth", "Equal"},
		} {
			m, ok := set.Row("go", resolve.Identity{Outcome: resolve.External, Module: row.module, Members: []string{row.member}})
			if ok && (len(m.lifecycle[0]) > 0) == (row.is == "soup-test") {
				got = append(got, row.is)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %v, want %s", name, got, c.want)
		}
	}
}

func TestExtendedRejects(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files map[string]string
		err   string
	}{
		"name of a built-in table":      {map[string]string{"testify.yaml": soupChecks}, "there is another table checks/testify"},
		"one name in two formats":       {map[string]string{"soup.yaml": soupChecks, "soup.yml": soupChecks}, "there is another table checks/soup"},
		"both kinds in one file":        {map[string]string{"soup.yaml": soupChecks + "  It: {registers: test, by: call}\n"}, `missing "effect"`},
		"framework of a built-in table": {map[string]string{"soup.yaml": strings.Replace(soupChecks, "framework: soup", "framework: testify", 1)}, `"testify" is a framework that comes with thinmint`},
		"row of a built-in table":       {map[string]string{"soup.yaml": strings.NewReplacer("example.com/soup", "github.com/stretchr/testify/assert", "Eq", "Equal").Replace(soupChecks)}, "the built-in table testify has this row already: checks go import github.com/stretchr/testify/assert.Equal"},
		"no table":                      {map[string]string{"soup.txt": soupChecks}, "bundle needs"},
	} {
		if _, err := Extended(directory(t, c.files)); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: got %v, want %q", name, err, c.err)
		}
	}
}

func TestExtendedRejectsSplitModuleBuiltinCollision(t *testing.T) {
	t.Parallel()
	colliding := directory(t, map[string]string{
		"soup_py.yaml": "framework: soup\nsurfaces: [py]\nbind: [{import: pytest.mark}]\nnames:\n  skip: {registers: test, by: annotation}\n",
	})
	if _, err := Extended(colliding); err == nil {
		t.Fatal("Extended accepted split-module table colliding with built-in pytest.mark.skip")
	}

	nonColliding := directory(t, map[string]string{
		"soup_py.yaml": "framework: soup\nsurfaces: [py]\nbind: [{import: pytest.mark}]\nnames:\n  custom_marker: {registers: test, by: annotation}\n",
	})
	if _, err := Extended(nonColliding); err != nil {
		t.Fatalf("Extended rejected non-colliding pytest.mark entry: %v", err)
	}
}

// TestExtendedNoPathIgnoresPlantedWorkingTreeFiles verifies that Extended("")
// never auto-discovers framework tables from the current working directory,
// while passing the same planted file explicitly loads it.
func TestExtendedNoPathIgnoresPlantedWorkingTreeFiles(t *testing.T) {
	dir := t.TempDir()
	plantedHidden := filepath.Join(dir, ".thinmint", "frameworks.yaml")
	plantedRoot := filepath.Join(dir, "frameworks.yaml")
	if err := os.MkdirAll(filepath.Dir(plantedHidden), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{plantedHidden, plantedRoot} {
		if err := os.WriteFile(p, []byte(soupChecks), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)

	soupID := resolve.Identity{Outcome: resolve.External, Module: "example.com/soup", Members: []string{"Same"}}
	testifyID := resolve.Identity{Outcome: resolve.External, Module: "github.com/stretchr/testify/assert", Members: []string{"Equal"}}

	defaultSet, err := Extended("")
	if err != nil {
		t.Fatalf("Extended(\"\") failed: %v", err)
	}
	if _, ok := defaultSet.Row("go", soupID); ok {
		t.Fatal("Extended(\"\") unexpectedly loaded planted framework table from working tree")
	}
	if _, ok := defaultSet.Row("go", testifyID); !ok {
		t.Fatal("Extended(\"\") lost built-in testify table in working tree with planted config")
	}

	explicitSet, err := Extended(plantedHidden)
	if err != nil {
		t.Fatalf("Extended(explicit) failed: %v", err)
	}
	if _, ok := explicitSet.Row("go", soupID); !ok {
		t.Fatal("Extended(explicit) did not load the explicitly selected framework table")
	}
	if _, ok := explicitSet.Row("go", testifyID); !ok {
		t.Fatal("Extended(explicit) lost built-in testify table alongside explicit config")
	}
}
