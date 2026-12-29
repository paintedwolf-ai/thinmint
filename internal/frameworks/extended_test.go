package frameworks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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

func resolveCallIdentities(t *testing.T, set *Set, path, src string) []resolve.Identity {
	t.Helper()
	surface, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no surface for %s", path)
	}
	tree, err := syntax.Parse(path, surface, []byte(src))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: err=%v losses=%d", path, err, len(tree.Losses()))
	}
	prog := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	var out []resolve.Identity
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Call {
			if kids := n.Children(); len(kids) > 0 && kids[0].Valid() {
				out = append(out, prog.Identity(kids[0]))
			}
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())
	return out
}

func TestExtendedDottedAmbientCollisionsAndControls(t *testing.T) {
	t.Parallel()
	jsSurfaces := []struct {
		surface string
		ext     string
	}{
		{"js", ".js"},
		{"ts", ".ts"},
		{"tsx", ".tsx"},
	}

	// Direction 1: builtin dotted ambient (expect.assertions) vs added import/base/provided: expect.
	for _, way := range []string{"import", "base", "provided"} {
		t.Run("direction1-rejects-"+way+"-expect-assertions", func(t *testing.T) {
			t.Parallel()
			colliding := directory(t, map[string]string{
				"soup_expect.yaml": "framework: soup\nsurfaces: [js, ts, tsx]\nbind:\n- {" + way + ": expect}\nnames:\n  assertions: {effect: check, kind: truthy, subject: {argument: 0}}\n",
			})
			_, err := Extended(colliding)
			var conflict *rowConflictError
			if !errors.As(err, &conflict) || conflict.row.target != "expect.assertions" {
				t.Fatalf("way=%s: got err=%v (conflict=%+v), want conflict on expect.assertions", way, err, conflict)
			}
		})
	}

	// Direction 2: added dotted ambient (assert.ok) vs builtin node-assert external binding.
	t.Run("direction2-rejects-ambient-assert-ok", func(t *testing.T) {
		t.Parallel()
		colliding := directory(t, map[string]string{
			"soup_assert.yaml": "framework: custom_soup\nsurfaces: [js, ts, tsx]\nbind:\n- {ambient: true}\nnames:\n  assert.ok: {effect: check, kind: truthy, subject: {argument: 0}}\n",
		})
		_, err := Extended(colliding)
		var conflict *rowConflictError
		if !errors.As(err, &conflict) || conflict.builtin != "node-assert" || conflict.row.target != "assert.ok" {
			t.Fatalf("got err=%v (conflict=%+v), want builtin node-assert conflict on assert.ok", err, conflict)
		}
	})

	// Multi-segment tail collision: added dotted ambient pytest.mark.skip vs builtin pytest.
	t.Run("multi-segment-ambient-collides-with-builtin-pytest-mark-skip", func(t *testing.T) {
		t.Parallel()
		colliding := directory(t, map[string]string{
			"soup_py_ambient.yaml": "framework: custom_py\nsurfaces: [py]\nbind:\n- {ambient: true}\nnames:\n  pytest.mark.skip: {registers: test, by: annotation}\n",
		})
		_, err := Extended(colliding)
		var conflict *rowConflictError
		if !errors.As(err, &conflict) || conflict.builtin != "pytest" || conflict.row.target != "pytest.mark.skip" {
			t.Fatalf("got err=%v (conflict=%+v), want builtin pytest conflict on pytest.mark.skip", err, conflict)
		}
	})

	// Legal controls resolved through real JS, TS, and TSX resolution:
	// - non-colliding dotted ambient (assert.custom_check)
	// - multi-segment ambient tail (assert.nested.deep)
	// - distinct module name (custom-pkg/expect.assertions)
	// - loaded callable + custom member on node:assert
	// - enabled subsets and permitted built-in overlap (jest + vitest expect.assertions)
	t.Run("like-check-table-with-names-without-effect-loads-as-checks", func(t *testing.T) {
		t.Parallel()
		dir := directory(t, map[string]string{
			"custom_chai.yaml": "framework: custom_chai\nsurfaces: [js]\nbind:\n- {import: custom-chai}\nlike: chai-assert\nnames:\n  equal: {failure: record}\n",
		})
		set, err := Extended(dir)
		if err != nil {
			t.Fatalf("Extended(like check table with names without effect) failed: %v", err)
		}
		var found *Table
		for _, tbl := range set.Tables() {
			if tbl.Framework == "custom_chai" {
				found = tbl
				break
			}
		}
		if found == nil || len(found.Checks["equal"]) == 0 || found.Checks["equal"][0].Failure != "record" {
			t.Fatalf("expected custom_chai to load as a check table inheriting from chai-assert, got %+v", found)
		}
	})

	t.Run("like-dual-kind-disambiguates-by-content", func(t *testing.T) {
		t.Parallel()
		// Lifecycle direction: like: vitest with lifecycle alias registers tests.
		lifeDir := directory(t, map[string]string{
			"custom_runner.yaml": "framework: custom_runner\nsurfaces: [js, ts, tsx]\nbind:\n- {import: custom-vitest}\nlike: vitest\nnames:\n  spec: test\n",
		})
		lifeSet, err := Extended(lifeDir)
		if err != nil {
			t.Fatalf("Extended(like vitest lifecycle alias) failed: %v", err)
		}
		m, ok := lifeSet.Row("ts", resolve.Identity{Outcome: resolve.External, Module: "custom-vitest", Members: []string{"spec"}})
		if !ok || len(m.lifecycle[0]) == 0 {
			t.Fatalf("expected custom-vitest.spec to load as lifecycle registration, got ok=%v match=%+v", ok, m)
		}

		// Checks direction: like: vitest with check override loads as check table.
		checkDir := directory(t, map[string]string{
			"custom_expect.yaml": "framework: custom_expect\nsurfaces: [js, ts, tsx]\nbind:\n- {import: custom-expect}\nlike: vitest\nnames:\n  expect.unreachable: {failure: record}\n",
		})
		checkSet, err := Extended(checkDir)
		if err != nil {
			t.Fatalf("Extended(like vitest check override) failed: %v", err)
		}
		cm, ok := checkSet.Row("ts", resolve.Identity{Outcome: resolve.External, Module: "custom-expect", Members: []string{"expect", "unreachable"}})
		if !ok || len(cm.checks[0]) == 0 || cm.checks[0][0].Failure != "record" {
			t.Fatalf("expected custom-expect.expect.unreachable to load as check row, got ok=%v match=%+v", ok, cm)
		}

		// Ambiguous direction: like: vitest valid as both kinds must fail with disambiguation guidance.
		ambigDir := directory(t, map[string]string{
			"custom_ambig.yaml": "framework: custom_ambig\nsurfaces: [js, ts, tsx]\nbind:\n- {import: custom-ambig}\nlike: vitest\n",
		})
		if _, err := Extended(ambigDir); err == nil || !strings.Contains(err.Error(), "both a check table and a lifecycle table") {
			t.Fatalf("Extended(ambiguous like vitest) = %v, want disambiguation error", err)
		}

		// Invalid in both directions: a name wrong in both check and lifecycle tables must report both distinct errors.
		bothInvalidDir := directory(t, map[string]string{
			"custom_bad.yaml": "framework: custom_bad\nsurfaces: [js, ts, tsx]\nbind:\n- {import: custom-bad}\nlike: vitest\nnames:\n  bogus_entry: {effect: bogus}\n",
		})
		_, err = Extended(bothInvalidDir)
		if err == nil || !strings.Contains(err.Error(), "invalid as both") {
			t.Fatalf("Extended(invalid as both) = %v, want invalid-as-both error", err)
		}
		var checksCause, lifeCause string
		for _, line := range strings.Split(err.Error(), "\n") {
			if c, ok := strings.CutPrefix(strings.TrimSpace(line), "checks:"); ok {
				checksCause = strings.TrimSpace(c)
			}
			if c, ok := strings.CutPrefix(strings.TrimSpace(line), "lifecycle:"); ok {
				lifeCause = strings.TrimSpace(c)
			}
		}
		if checksCause == "" || lifeCause == "" || checksCause == lifeCause {
			t.Fatalf("Extended(invalid as both) must report distinct non-empty causes; checks=%q lifecycle=%q full=%v", checksCause, lifeCause, err)
		}
	})

	t.Run("legal-controls-and-real-resolution-across-js-ts-tsx", func(t *testing.T) {
		t.Parallel()
		legal := directory(t, map[string]string{
			"custom_ambient.yaml": "framework: custom_ambient\nsurfaces: [js, ts, tsx]\nbind:\n- {ambient: true}\nnames:\n  expect.custom_check: {effect: check, kind: truthy, subject: {argument: 0}}\n  expect.nested.deep: {effect: check, kind: truthy, subject: {argument: 0}}\n  assert.custom_check: {effect: check, kind: truthy, subject: {argument: 0}}\n",
			"custom_pkg.yaml":     "framework: custom_pkg\nsurfaces: [js, ts, tsx]\nbind:\n- {import: \"custom-pkg/expect\"}\nnames:\n  assertions: {effect: check, kind: truthy, subject: {argument: 0}}\n",
			"custom_assert.yaml":  "framework: custom_assert\nsurfaces: [js, ts, tsx]\nbind:\n- {import: \"node:assert\"}\nnames:\n  custom_check: {effect: check, kind: truthy, subject: {argument: 0}}\n",
		})
		set, err := Extended(legal)
		if err != nil {
			t.Fatalf("Extended(legal controls) failed: %v", err)
		}

		src := `import { assertions } from 'custom-pkg/expect'
const nodeAssert = require('node:assert')
expect.assertions(1)
assertions(1)
nodeAssert.ok(1)
expect.custom_check(1)
expect.nested.deep(1)
nodeAssert(1)
nodeAssert.custom_check(1)
`
		for _, tc := range jsSurfaces {
			ids := resolveCallIdentities(t, set, "sample"+tc.ext, src)
			// Expect calls: require('node:assert'), expect.assertions(1), assertions(1),
			// nodeAssert.ok(1), expect.custom_check(1), expect.nested.deep(1), nodeAssert(1), nodeAssert.custom_check(1).
			if len(ids) != 8 {
				t.Fatalf("%s: got %d call identities, want 8: %+v", tc.surface, len(ids), ids)
			}

			// 1. Permitted built-in overlap: expect.assertions still matches both jest and vitest,
			//    and narrows cleanly when restricted to an enabled runner subset.
			expMatch, ok := set.Row(tc.surface, ids[1])
			if !ok || len(expMatch.From) != 2 {
				t.Fatalf("%s: expect.assertions Row = (ok=%v, from=%+v), want 2 built-in origins", tc.surface, ok, expMatch.From)
			}
			for _, runner := range []string{"vitest", "jest"} {
				rMatch, ok := set.Row(tc.surface, ids[1], runner)
				if !ok || len(rMatch.From) != 1 || rMatch.From[0].Framework != runner {
					t.Fatalf("%s: %s subset expect.assertions = (ok=%v, from=%+v), want single %s", tc.surface, runner, ok, rMatch.From, runner)
				}
			}

			// 2. Module distinction: custom-pkg/expect assertions resolves only to custom_pkg.
			pkgMatch, ok := set.Row(tc.surface, ids[2])
			if !ok || len(pkgMatch.From) != 1 || pkgMatch.From[0].Framework != "custom_pkg" {
				t.Fatalf("%s: custom-pkg/expect.assertions = (ok=%v, from=%+v), want single custom_pkg", tc.surface, ok, pkgMatch.From)
			}

			// 3. Builtin assert.ok remains unambiguous.
			okMatch, ok := set.Row(tc.surface, ids[3])
			if !ok || len(okMatch.From) != 1 || okMatch.From[0].Framework != "node:assert" {
				t.Fatalf("%s: assert.ok = (ok=%v, from=%+v), want single node:assert", tc.surface, ok, okMatch.From)
			}

			// 4. Legal non-colliding dotted ambient and multi-segment tail resolve cleanly.
			for _, idx := range []int{4, 5} {
				m, ok := set.Row(tc.surface, ids[idx])
				if !ok || len(m.From) != 1 || m.From[0].Framework != "custom_ambient" {
					t.Fatalf("%s: call[%d] (%+v) = (ok=%v, from=%+v), want single custom_ambient", tc.surface, idx, ids[idx], ok, m.From)
				}
			}

			// 5. Loaded callable + member on require('node:assert').
			callMatch, ok := set.Row(tc.surface, ids[6])
			if !ok || len(callMatch.From) != 1 || callMatch.From[0].Framework != "node:assert" {
				t.Fatalf("%s: nodeAssert(1) = (ok=%v, from=%+v), want single node:assert", tc.surface, ok, callMatch.From)
			}
			memMatch, ok := set.Row(tc.surface, ids[7])
			if !ok || len(memMatch.From) != 1 || memMatch.From[0].Framework != "custom_assert" {
				t.Fatalf("%s: nodeAssert.custom_check(1) = (ok=%v, from=%+v), want single custom_assert", tc.surface, ok, memMatch.From)
			}
		}
	})
}

func TestConventionOptions(t *testing.T) {
	for name, text := range map[string]string{
		"soup.yaml": `framework: soup
surfaces: [py]
bind: [{ambient: true}]
settings: [{file: soup.ini, sections: [soup]}]
names:
  taste: {registers: test, by: convention, convention: {kind: function, files: [case.py], file_option: cases}}`,
		"soup.json": `{"framework":"soup","surfaces":["py"],"bind":[{"ambient":true}],
"settings":[{"file":"soup.ini","sections":["soup"]}],
"names":{"taste":{"registers":"test","by":"convention","convention":{"kind":"function","files":["case.py"],"file_option":"cases"}}}}`,
	} {
		set, err := Extended(directory(t, map[string]string{name: text}))
		if err != nil {
			t.Fatal(err)
		}
		var convention *Convention
		for _, m := range set.Registrations("py") {
			if m.From[0].Framework == "soup" {
				if row, _ := m.Lifecycle(Call{}); row != nil {
					convention = row.Convention
				}
			}
		}
		if !set.Configures("soup.ini") || convention == nil || convention.FileOption != "cases" {
			t.Errorf("%s: missing filename selection, got %+v", name, convention)
		}

		bad := strings.Replace(text, "file_option", "files_option", 1)
		_, err = Extended(directory(t, map[string]string{name: bad}))
		var problem docload.Error
		if !errors.As(err, &problem) || filepath.Base(problem.File) != name || !strings.Contains(problem.Message, "files_option") {
			t.Errorf("%s: expected error for files_option, got %v", name, err)
		}
	}
}
