package frameworks

import (
	"errors"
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
	for _, way := range []string{"import", "base", "provided"} {
		t.Run("rejects-"+way+"-pytest-mark-skip", func(t *testing.T) {
			t.Parallel()
			colliding := directory(t, map[string]string{
				"soup_py.yaml": "framework: soup\nsurfaces: [py]\nbind: [{" + way + ": pytest.mark}]\nnames:\n  skip: {registers: test, by: annotation}\n",
			})
			_, err := Extended(colliding)
			var conflict *rowConflictError
			if !errors.As(err, &conflict) || conflict.builtin != "pytest" || conflict.row.target != "pytest.mark.skip" {
				t.Fatalf("way=%s: got err=%v (conflict=%+v), want built-in pytest / target pytest.mark.skip", way, err, conflict)
			}
		})
	}

	t.Run("admits-non-competing-surface-base-control", func(t *testing.T) {
		t.Parallel()
		otherSurface := directory(t, map[string]string{
			"soup_go.yaml": "framework: soup\nsurfaces: [go]\nbind: [{base: pytest.mark}]\nnames:\n  skip: {registers: test, by: annotation}\n",
		})
		if _, err := Extended(otherSurface); err != nil {
			t.Fatalf("Extended rejected non-competing surface control: %v", err)
		}
	})

	t.Run("admits-and-resolves-custom-marker-both-splits", func(t *testing.T) {
		t.Parallel()
		nonColliding := directory(t, map[string]string{
			"soup_py.yaml": "framework: soup\nsurfaces: [py]\nbind: [{import: pytest.mark}]\nnames:\n  custom_marker: {registers: test, by: annotation}\n",
		})
		set, err := Extended(nonColliding)
		if err != nil {
			t.Fatalf("Extended rejected non-colliding pytest.mark entry: %v", err)
		}
		for _, id := range []resolve.Identity{
			{Outcome: resolve.External, Module: "pytest.mark", Members: []string{"custom_marker"}},
			{Outcome: resolve.External, Module: "pytest", Members: []string{"mark", "custom_marker"}},
		} {
			m, ok := set.Row("py", id)
			if !ok || len(m.From) != 1 || m.From[0].Framework != "soup" || m.From[0].Name != "custom_marker" {
				t.Errorf("Row(py, %s.%v) = (ok=%v, from=%+v), want single soup.custom_marker", id.Module, id.Members, ok, m.From)
			}
		}
		for _, id := range []resolve.Identity{
			{Outcome: resolve.External, Module: "pytest.mark", Members: []string{"skip"}},
			{Outcome: resolve.External, Module: "pytest", Members: []string{"mark", "skip"}},
		} {
			m, ok := set.Row("py", id)
			if !ok || len(m.From) != 1 || m.From[0].Framework != "pytest" || m.From[0].Name != "mark.skip" {
				t.Errorf("Row(py, %s.%v) = (ok=%v, from=%+v), want single built-in pytest.mark.skip", id.Module, id.Members, ok, m.From)
			}
		}
	})
}

func TestExtendedRejectsCallableModuleBuiltinCollision(t *testing.T) {
	t.Parallel()
	colliding := directory(t, map[string]string{
		"custom_assert.yaml": "framework: custom_assert\nsurfaces: [js, ts, tsx]\nbind:\n- {import: \"node:assert\", callable: custom_check}\nnames:\n  custom_check: {effect: check, kind: falsy, subject: {argument: 0}}\n",
	})
	_, err := Extended(colliding)
	var conflict *rowConflictError
	if !errors.As(err, &conflict) || conflict.builtin != "node-assert" || conflict.row.target != "node:assert" || conflict.row.key != "checks js callable node:assert" {
		t.Fatalf("Extended(custom callable on node:assert): got %v (conflict=%+v), want built-in node-assert callable conflict", err, conflict)
	}

	// No-callable control: adding a new member without callable on the same module is allowed and resolves cleanly.
	noCallable := directory(t, map[string]string{
		"custom_assert.yaml": "framework: custom_assert\nsurfaces: [js, ts, tsx]\nbind:\n- {import: \"node:assert\"}\nnames:\n  custom_check: {effect: check, kind: falsy, subject: {argument: 0}}\n",
	})
	set, err := Extended(noCallable)
	if err != nil {
		t.Fatalf("Extended(non-callable member on node:assert) failed: %v", err)
	}
	m, ok := set.Row("js", resolve.Identity{Outcome: resolve.External, Module: "node:assert", Members: []string{"custom_check"}})
	if !ok || len(m.From) != 1 || m.From[0].Framework != "custom_assert" {
		t.Fatalf("Row(js, node:assert.custom_check) = (ok=%v, from=%+v), want single custom_assert", ok, m.From)
	}

	// Non-competing surface control: callable on a surface where node:assert is not bound is allowed.
	otherSurface := directory(t, map[string]string{
		"custom_assert_py.yaml": "framework: custom_assert_py\nsurfaces: [py]\nbind:\n- {import: \"node:assert\", callable: custom_check}\nnames:\n  custom_check: {effect: check, kind: falsy, subject: {argument: 0}}\n",
	})
	if _, err := Extended(otherSurface); err != nil {
		t.Fatalf("Extended(non-competing surface callable) failed: %v", err)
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
