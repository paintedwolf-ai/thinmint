package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func scanRC11Fixture(t *testing.T, policyPath string, files map[string]string) *engine.Report {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan, err := compile(policyPath, false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestRC11NullableLookupContract(t *testing.T) {
	t.Run("python_dict_vs_raising_method_vs_unresolved", func(t *testing.T) {
		rep := scanRC11Fixture(t, "", map[string]string{
			"store.py": `class StrictStore:
    def get(self, key):
        raise KeyError(key)
`,
			"test_lookup.py": `import os
from store import StrictStore

def test_proven_dict_literal():
    data = {"a": 1}
    first = data.get("missing")
    assert data.get("missing") == first

def test_proven_dict_ctor():
    data = dict(a=1)
    first = data.get("missing")
    assert data.get("missing") == first

def test_proven_os_environ():
    first = os.environ.get("MISSING_KEY")
    assert os.environ.get("MISSING_KEY") == first

def test_custom_raising_get_clears():
    store = StrictStore()
    first = store.get("missing")
    assert store.get("missing") == first

def test_unresolved_receiver_abstains():
    store = get_store()
    first = store.get("missing")
    assert store.get("missing") == first
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		firedT650 := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T650" {
					firedT650[g.Test] = true
				}
			}
		}

		want := map[string]bool{
			"test_proven_dict_literal":          true,
			"test_proven_dict_ctor":             true,
			"test_proven_os_environ":            true,
			"test_custom_raising_get_clears":    false,
			"test_unresolved_receiver_abstains": false,
		}
		for name, expect := range want {
			if !discovered[name] {
				t.Fatalf("test %s not discovered (discovered=%v)", name, discovered)
			}
			if firedT650[name] != expect {
				t.Errorf("%s: T650 fired=%v, want %v", name, firedT650[name], expect)
			}
		}
	})

	t.Run("web_dom_vs_raising_method_vs_unresolved", func(t *testing.T) {
		rep := scanRC11Fixture(t, "", map[string]string{
			"dom.ts": `export class StrictDom {
  querySelector(sel: string): string {
    throw new Error("missing " + sel);
  }
}
`,
			"lookup.test.ts": `import { StrictDom } from "./dom";

test("proven document querySelector", () => {
  const a = document.querySelector("a");
  expect(document.querySelector("a")).toBe(a);
});

test("proven document getElementById", () => {
  const a = document.getElementById("a");
  expect(document.getElementById("a")).toBe(a);
});

test("proven created element querySelector", () => {
  const el = document.createElement("div");
  const a = el.querySelector("a");
  expect(el.querySelector("a")).toBe(a);
});

test("created element getElementById clears", () => {
  const el = document.createElement("div");
  const a = el.getElementById("a");
  expect(el.getElementById("a")).toBe(a);
});

test("custom raising querySelector clears", () => {
  const dom = new StrictDom();
  const a = dom.querySelector("a");
  expect(dom.querySelector("a")).toBe(a);
});

test("unresolved receiver abstains", () => {
  const a = root.querySelector("a");
  expect(root.querySelector("a")).toBe(a);
});

test("shadowed document abstains", () => {
  const document = getDoc();
  const a = document.querySelector("a");
  expect(document.querySelector("a")).toBe(a);
});
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		firedT650 := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T650" {
					firedT650[g.Test] = true
				}
			}
		}

		want := map[string]bool{
			"proven document querySelector":         true,
			"proven document getElementById":        true,
			"proven created element querySelector":  true,
			"created element getElementById clears": false,
			"custom raising querySelector clears":   false,
			"unresolved receiver abstains":          false,
			"shadowed document abstains":            false,
		}
		for name, expect := range want {
			if !discovered[name] {
				t.Fatalf("test %s not discovered (discovered=%v)", name, discovered)
			}
			if firedT650[name] != expect {
				t.Errorf("%s: T650 fired=%v, want %v", name, firedT650[name], expect)
			}
		}
	})

	t.Run("nullable_lookup_three_valued_truth", func(t *testing.T) {
		policyDir := t.TempDir()
		policyPath := filepath.Join(policyDir, "lookup_truth.yaml")
		if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: E650_POS
    title: Nullable lookup true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [nullable_lookup, item.subject]
    witness: source_span
    risk: Subject is nullable lookup.
    advice: Check presence.
  - id: E650_NEG
    title: Nullable lookup false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [nullable_lookup, item.subject]
    witness: source_span
    risk: Subject is not nullable lookup.
    advice: None.
`), 0o644); err != nil {
			t.Fatal(err)
		}

		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"store.py": `class StrictStore:
    def get(self, key):
        raise KeyError(key)
`,
			"test_truth.py": `from store import StrictStore

def test_true():
    d = {"a": 1}
    assert d.get("k") == None

def test_false():
    s = StrictStore()
    assert s.get("k") == None

def test_unknown():
    s = get_store()
    assert s.get("k") == None

def test_unresolved_ctor_unknown():
    s = ExternalStore()
    assert s.get("k") == None
`,
		})

		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["test_true"]["E650_POS"] || fired["test_true"]["E650_NEG"] {
			t.Fatalf("test_true expected POS=true NEG=false, got %v", fired["test_true"])
		}
		if fired["test_false"]["E650_POS"] || !fired["test_false"]["E650_NEG"] {
			t.Fatalf("test_false expected POS=false NEG=true, got %v", fired["test_false"])
		}
		if fired["test_unknown"]["E650_POS"] || fired["test_unknown"]["E650_NEG"] {
			t.Fatalf("test_unknown expected both withheld (Unknown), got %v", fired["test_unknown"])
		}
		if fired["test_unresolved_ctor_unknown"]["E650_POS"] || fired["test_unresolved_ctor_unknown"]["E650_NEG"] {
			t.Fatalf("test_unresolved_ctor_unknown expected both withheld (Unknown), got %v", fired["test_unresolved_ctor_unknown"])
		}
	})

	t.Run("module_level_shadowing_of_dict_and_document", func(t *testing.T) {
		policyDir := t.TempDir()
		policyPath := filepath.Join(policyDir, "lookup_truth.yaml")
		if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: E650_POS
    title: Nullable lookup true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [nullable_lookup, item.subject]
    witness: source_span
    risk: Subject is nullable lookup.
    advice: Check presence.
  - id: E650_NEG
    title: Nullable lookup false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [nullable_lookup, item.subject]
    witness: source_span
    risk: Subject is not nullable lookup.
    advice: None.
`), 0o644); err != nil {
			t.Fatal(err)
		}

		files := map[string]string{
			"test_shadow_dict_def.py": `def dict(**kw):
    return make_store(kw)

def test_module_def_dict():
    d = dict(a=1)
    first = d.get("missing")
    assert d.get("missing") == first
`,
			"test_shadow_dict_assign.py": `dict = make_store

def test_module_assign_dict():
    d = dict(a=1)
    first = d.get("missing")
    assert d.get("missing") == first
`,
			"test_shadow_dict_import.py": `from custom_store import dict

def test_module_import_dict():
    d = dict(a=1)
    first = d.get("missing")
    assert d.get("missing") == first
`,
			"shadow_doc_const.test.ts": `const document = makeFakeDoc();

test("module const document abstains", () => {
  const a = document.querySelector("a");
  expect(document.querySelector("a")).toBe(a);
});
`,
			"shadow_doc_import.test.ts": `import document from "./fake-doc";

test("module import document abstains", () => {
  const a = document.querySelector("a");
  expect(document.querySelector("a")).toBe(a);
});
`,
		}

		// Bundled T650 must abstain on every module-shadowed case.
		bundled := scanRC11Fixture(t, "", files)
		for _, g := range bundled.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T650" {
					t.Errorf("module-shadowed %s unexpectedly fired T650", g.Test)
				}
			}
		}

		// Three-valued probe: both positive and negated rules must abstain (Unknown).
		rep := scanRC11Fixture(t, policyPath, files)
		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		for _, name := range []string{
			"test_module_def_dict",
			"test_module_assign_dict",
			"test_module_import_dict",
			"module const document abstains",
			"module import document abstains",
		} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if fired[name]["E650_POS"] || fired[name]["E650_NEG"] {
				t.Errorf("%s expected Unknown (both withheld), got %v", name, fired[name])
			}
		}
	})
}

func TestRC11SizeOfContract(t *testing.T) {
	policyDir := t.TempDir()
	policyPath := filepath.Join(policyDir, "size_truth.yaml")
	if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: ESIZE_POS
    title: Standard size true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [size, item.subject]
    witness: source_span
    risk: Subject is size projection.
    advice: Check contents.
  - id: ESIZE_NEG
    title: Standard size false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [size, item.subject]
    witness: source_span
    risk: Subject is not size projection.
    advice: None.
`), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("java_standard_collection_vs_custom_size_vs_unresolved", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"src/main/java/Box.java": `public class Box {
  public int size() {
    return 42;
  }
}
`,
			"src/test/java/SizeTest.java": `import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

public class SizeTest {
  @Test
  public void resolvedStandardCollection() {
    List<String> items = new ArrayList<>();
    assertEquals(2, items.size());
  }

  @Test
  public void customSizeMethodClears() {
    Box b = new Box();
    assertEquals(42, b.size());
  }

  @Test
  public void unresolvedReceiverIsUnknown() {
    var x = fetch();
    assertEquals(2, x.size());
  }

  @Test
  public void unresolvedExternalCtorIsUnknown() {
    var x = new ExternalBox();
    assertEquals(2, x.size());
  }
}
`,
		})

		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["SizeTest.resolvedStandardCollection"]["ESIZE_POS"] || fired["SizeTest.resolvedStandardCollection"]["ESIZE_NEG"] {
			t.Fatalf("resolvedStandardCollection expected POS=true NEG=false, got %v", fired["SizeTest.resolvedStandardCollection"])
		}
		if fired["SizeTest.customSizeMethodClears"]["ESIZE_POS"] || !fired["SizeTest.customSizeMethodClears"]["ESIZE_NEG"] {
			t.Fatalf("customSizeMethodClears expected POS=false NEG=true, got %v", fired["SizeTest.customSizeMethodClears"])
		}
		if fired["SizeTest.unresolvedReceiverIsUnknown"]["ESIZE_POS"] || fired["SizeTest.unresolvedReceiverIsUnknown"]["ESIZE_NEG"] {
			t.Fatalf("unresolvedReceiverIsUnknown expected both withheld (Unknown), got %v", fired["SizeTest.unresolvedReceiverIsUnknown"])
		}
		if fired["SizeTest.unresolvedExternalCtorIsUnknown"]["ESIZE_POS"] || fired["SizeTest.unresolvedExternalCtorIsUnknown"]["ESIZE_NEG"] {
			t.Fatalf("unresolvedExternalCtorIsUnknown expected both withheld (Unknown), got %v", fired["SizeTest.unresolvedExternalCtorIsUnknown"])
		}
	})

	t.Run("java_import_binding_and_factory_controls", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"src/test/java/StdImportTest.java": `import java.util.List;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

public class StdImportTest {
  @Test
  public void importedJavaUtilListType() {
    List<String> items = fetch();
    assertEquals(2, items.size());
  }

  @Test
  public void importedJavaUtilListFactory() {
    var items = List.of("a", "b");
    assertEquals(2, items.size());
  }
}
`,
			"src/test/java/CustomImportTest.java": `import custom.List;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

public class CustomImportTest {
  @Test
  public void customListImportAbstains() {
    List<String> items = fetch();
    assertEquals(2, items.size());
  }

  @Test
  public void customListFactoryAbstains() {
    var items = List.of("a", "b");
    assertEquals(2, items.size());
  }

  @Test
  public void explicitCustomQualifiedAbstains() {
    custom.List<String> items = fetch();
    assertEquals(2, items.size());
  }

  @Test
  public void explicitJavaUtilQualifiedMatches() {
    java.util.List<String> items = fetch();
    assertEquals(2, items.size());
  }
}
`,
			"src/test/java/UnimportedFactoryTest.java": `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

public class UnimportedFactoryTest {
  @Test
  public void unimportedListFactoryAbstains() {
    var items = List.of("a", "b");
    assertEquals(2, items.size());
  }

  @Test
  public void unimportedListTypeAbstains() {
    List<String> items = fetch();
    assertEquals(2, items.size());
  }
}
`,
			"src/main/java/demo/List.java": `package demo;
public class List<T> {
  public int size() { return 99; }
}
`,
			"src/test/java/demo/WildcardShadowTest.java": `package demo;
import java.util.*;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

public class WildcardShadowTest {
  @Test
  public void wildcardSamePackageListAbstains() {
    List<String> items = fetch();
    assertEquals(2, items.size());
  }
}
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}

		for _, name := range []string{
			"StdImportTest.importedJavaUtilListType",
			"StdImportTest.importedJavaUtilListFactory",
			"CustomImportTest.explicitJavaUtilQualifiedMatches",
		} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if !fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected POS=true NEG=false, got %v", name, fired[name])
			}
		}

		for _, name := range []string{
			"CustomImportTest.customListImportAbstains",
			"CustomImportTest.customListFactoryAbstains",
			"CustomImportTest.explicitCustomQualifiedAbstains",
			"UnimportedFactoryTest.unimportedListFactoryAbstains",
			"UnimportedFactoryTest.unimportedListTypeAbstains",
			"WildcardShadowTest.wildcardSamePackageListAbstains",
		} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected Unknown (both withheld), got %v", name, fired[name])
			}
		}
	})

	t.Run("web_receiver_member_combinations", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"size_combos.test.ts": `test("array length matches", () => {
  const arr = [1, 2];
  expect(arr.length).toBe(2);
});

test("string length matches", () => {
  const s = "ab";
  expect(s.length).toBe(2);
});

test("map length abstains", () => {
  const m = new Map<string, number>();
  expect((m as any).length).toBe(2);
});

test("set length abstains", () => {
  const s = new Set<string>();
  expect((s as any).length).toBe(2);
});

test("plain object length abstains", () => {
  const obj = { length: 2 };
  expect(obj.length).toBe(2);
});
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}

		for _, name := range []string{"array length matches", "string length matches"} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if !fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected POS=true NEG=false, got %v", name, fired[name])
			}
		}
		for _, name := range []string{"map length abstains", "set length abstains", "plain object length abstains"} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected Unknown (both withheld), got %v", name, fired[name])
			}
		}
	})

	t.Run("js_toHaveLength_vs_unresolved_dot_length_revision", func(t *testing.T) {
		base := map[string]string{
			"matcher.test.js": `it("toHaveLength",()=>{const value=render(1); expect(value).toEqual("ab")})
it("unresolvedLength",()=>{const value=render(1); expect(value).toEqual("ab")})`,
		}
		now := map[string]string{
			"matcher.test.js": `it("toHaveLength",()=>{const value=render(1); expect(value).toHaveLength(2)})
it("unresolvedLength",()=>{const value=render(1); expect(value.length).toBe(2)})`,
		}
		rep := scanRevisions(t, base, now, "T501", "T654")
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["toHaveLength"]["T501"] {
			t.Errorf("toHaveLength expected T501 to fire, got %v", fired["toHaveLength"])
		}
		if fired["unresolvedLength"]["T501"] || fired["unresolvedLength"]["T654"] {
			t.Errorf("unresolvedLength expected abstention, got %v", fired["unresolvedLength"])
		}
	})

	t.Run("python_builtin_len_vs_shadowed_len", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"test_len.py": `def test_builtin_len():
    xs = fetch()
    assert len(xs) == 2

def test_param_shadowed_len(len):
    xs = fetch()
    assert len(xs) == 2
`,
			"test_module_shadow_len.py": `def len(x):
    return 1

def test_module_def_shadowed_len():
    xs = fetch()
    assert len(xs) == 2
`,
			"test_module_import_len.py": `from custom_len import len

def test_module_import_shadowed_len():
    xs = fetch()
    assert len(xs) == 2
`,
		})
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["test_builtin_len"]["ESIZE_POS"] || fired["test_builtin_len"]["ESIZE_NEG"] {
			t.Fatalf("test_builtin_len expected POS=true NEG=false, got %v", fired["test_builtin_len"])
		}
		if fired["test_param_shadowed_len"]["ESIZE_POS"] || fired["test_param_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_param_shadowed_len expected both withheld (Unknown), got %v", fired["test_param_shadowed_len"])
		}
		if fired["test_module_def_shadowed_len"]["ESIZE_POS"] || fired["test_module_def_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_module_def_shadowed_len expected both withheld (Unknown), got %v", fired["test_module_def_shadowed_len"])
		}
		if fired["test_module_import_shadowed_len"]["ESIZE_POS"] || fired["test_module_import_shadowed_len"]["ESIZE_NEG"] {
			t.Fatalf("test_module_import_shadowed_len expected both withheld (Unknown), got %v", fired["test_module_import_shadowed_len"])
		}
	})

	t.Run("rust_typed_vec_size_does_not_imply_empty_iteration", func(t *testing.T) {
		files := map[string]string{
			"vec_loop.rs": `#[test]
fn opaque_nonempty_vec_loop_abstains() {
    let cases: Vec<i32> = vec![1, 2];
    for x in cases {
        assert_eq!(x, 1);
    }
}

#[test]
fn modeled_empty_array_loop_fires() {
    let cases: [i32; 0] = [];
    for x in cases {
        assert_eq!(x, 1);
    }
}

#[test]
fn typed_vec_size_without_cardinality() {
    let cases: Vec<i32> = load_cases();
    assert_eq!(cases.len(), 2);
}
`,
		}

		// Verify actual loop and shape facts directly in the lowered graph.
		idx := &graph.Index{}
		tracked := map[string]bool{}
		for path, body := range files {
			tracked[path] = true
			if err := idx.Add(path, []byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		tests := map[string]*graph.Test{}
		idx.Tests(tracked, func(gt *graph.Test) {
			tests[gt.Name] = gt
		})
		for _, name := range []string{
			"opaque_nonempty_vec_loop_abstains",
			"modeled_empty_array_loop_fires",
			"typed_vec_size_without_cardinality",
		} {
			if tests[name] == nil {
				t.Fatalf("graph test %s not discovered", name)
			}
		}
		opaqueLoopTest := tests["opaque_nonempty_vec_loop_abstains"]
		if len(opaqueLoopTest.Loops) != 1 || opaqueLoopTest.Loops[0].Guard == nil {
			t.Fatalf("opaque_nonempty_vec_loop_abstains expected 1 loop with guard, got %d", len(opaqueLoopTest.Loops))
		}
		opaqueInput := opaqueLoopTest.Loops[0].Guard
		if opaqueInput.StdKind != graph.StdCollection {
			t.Errorf("opaque_nonempty_vec_loop_abstains guard StdKind=%v, want StdCollection", opaqueInput.StdKind)
		}
		if opaqueInput.Kind == "collection" && len(opaqueInput.Args) == 0 {
			t.Errorf("opaque_nonempty_vec_loop_abstains guard must not be lowered as an empty collection literal")
		}

		emptyLoopTest := tests["modeled_empty_array_loop_fires"]
		if len(emptyLoopTest.Loops) != 1 || emptyLoopTest.Loops[0].Guard == nil {
			t.Fatalf("modeled_empty_array_loop_fires expected 1 loop with guard, got %d", len(emptyLoopTest.Loops))
		}
		emptyInput := emptyLoopTest.Loops[0].Guard
		if emptyInput.Kind != "collection" || len(emptyInput.Args) != 0 {
			t.Errorf("modeled_empty_array_loop_fires expected empty collection guard, got kind=%q args=%d", emptyInput.Kind, len(emptyInput.Args))
		}

		// Verify bundled T621 fires on the modeled empty array and abstains on opaque vec![...].
		bundled := scanRC11Fixture(t, "", files)
		discovered := map[string]bool{}
		for _, d := range bundled.Diagnostics {
			discovered[d.Test] = true
		}
		firedT621 := map[string]bool{}
		for _, g := range bundled.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T621" {
					firedT621[g.Test] = true
				}
			}
		}
		for _, name := range []string{
			"opaque_nonempty_vec_loop_abstains",
			"modeled_empty_array_loop_fires",
			"typed_vec_size_without_cardinality",
		} {
			if !discovered[name] {
				t.Fatalf("scan test %s not discovered", name)
			}
		}
		if firedT621["opaque_nonempty_vec_loop_abstains"] {
			t.Errorf("opaque_nonempty_vec_loop_abstains unexpectedly fired T621")
		}
		if !firedT621["modeled_empty_array_loop_fires"] {
			t.Errorf("modeled_empty_array_loop_fires expected T621 to fire")
		}

		// Verify typed Vec<i32> still proves standard size without implying empty cardinality.
		sizeRep := scanRC11Fixture(t, policyPath, files)
		firedSize := map[string]map[string]bool{}
		for _, g := range sizeRep.Groups {
			if firedSize[g.Test] == nil {
				firedSize[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				firedSize[g.Test][f.Rule.ID] = true
			}
		}
		if !firedSize["typed_vec_size_without_cardinality"]["ESIZE_POS"] || firedSize["typed_vec_size_without_cardinality"]["ESIZE_NEG"] {
			t.Errorf("typed_vec_size_without_cardinality expected POS=true NEG=false, got %v", firedSize["typed_vec_size_without_cardinality"])
		}
	})

	t.Run("rust_prelude_shadowing_and_import_controls", func(t *testing.T) {
		rep := scanRC11Fixture(t, policyPath, map[string]string{
			"direct_shadow.rs": `use custom::Vec;

#[test]
fn direct_user_vec_import_abstains() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}

#[test]
fn explicit_std_vec_still_matches() {
    let xs: std::vec::Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}

#[test]
fn fixed_array_type_still_matches() {
    let xs: [i32; 2] = load();
    assert_eq!(xs.len(), 2);
}
`,
			"grouped_shadow.rs": `use custom::{Vec};

#[test]
fn grouped_user_vec_import_abstains() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}
`,
			"grouped_mixed_shadow.rs": `use {std::string::String, custom::Vec};

#[test]
fn grouped_with_std_string_does_not_mask_custom_vec() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}

#[test]
fn grouped_std_string_still_matches() {
    let s: String = load();
    assert_eq!(s.len(), 2);
}
`,
			"aliased_shadow.rs": `use custom::MyVec as Vec;

#[test]
fn aliased_user_vec_import_abstains() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}
`,
			"wildcard_shadow.rs": `use custom::*;

#[test]
fn wildcard_import_abstains() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}
`,
			"nested_mod_shadow.rs": `mod inner {
    struct Vec<T>(T);

    #[test]
    fn nested_mod_struct_vec_abstains() {
        let xs: Vec<i32> = load();
        assert_eq!(xs.len(), 2);
    }
}

#[test]
fn outer_vec_unaffected_by_nested_mod() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}
`,
			"harmless_import.rs": `use custom::MyVec;

#[test]
fn harmless_similar_name_import_still_matches() {
    let xs: Vec<i32> = load();
    assert_eq!(xs.len(), 2);
}
`,
		})

		discovered := map[string]bool{}
		for _, d := range rep.Diagnostics {
			discovered[d.Test] = true
		}
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}

		for _, name := range []string{
			"explicit_std_vec_still_matches",
			"fixed_array_type_still_matches",
			"grouped_std_string_still_matches",
			"outer_vec_unaffected_by_nested_mod",
			"harmless_similar_name_import_still_matches",
		} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if !fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected POS=true NEG=false, got %v", name, fired[name])
			}
		}

		for _, name := range []string{
			"direct_user_vec_import_abstains",
			"grouped_user_vec_import_abstains",
			"grouped_with_std_string_does_not_mask_custom_vec",
			"aliased_user_vec_import_abstains",
			"wildcard_import_abstains",
			"nested_mod_struct_vec_abstains",
		} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if fired[name]["ESIZE_POS"] || fired[name]["ESIZE_NEG"] {
				t.Errorf("%s expected Unknown (both withheld), got %v", name, fired[name])
			}
		}
	})
}
