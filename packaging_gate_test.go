package main

import (
	"maps"
	"testing"
)

func TestImportRootGate(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const project = "[project]\nname='shop'\nversion='1.0'\n"
	const text = "[tool.example]\ndescription=\"\"\"\n[project]\n\"\"\"\n"
	for _, c := range []struct {
		name, root, test, manifest string
		assumed                    string
	}{
		{"own", "", "test_shop.py", project, ""},
		{"own under src", "src/", "src/shop/test_shop.py", project, ""},
		{"conventional", "src/", "tests/test_shop.py", project, "src"},
		{"nested", "src/", "apps/cart/tests/test_shop.py", "", "src"},
		{"ancestor", "", "tests/test_shop.py", project, "."},
		{"tool data", "", "tests/test_shop.py", text, "."},
	} {
		t.Run(c.name, func(t *testing.T) {
			const use = "from shop.lib import rate\ndef test_shop():\n    "
			repo, rules := gateRepository(t, map[string]string{
				"pyproject.toml":            c.manifest,
				c.root + "shop/__init__.py": "",
				c.root + "shop/lib.py":      "def rate(): return 2\n",
				c.test:                      use + "assert rate() == 2\n",
			})
			writeGateFiles(t, repo, map[string]string{c.test: use + "rate()\n    assert True\n"})
			for _, mode := range [][]string{nil, {"--changed", "HEAD"}} {
				args := []string{"scan", "--gate", "--rules-file", rules, "--format", "json"}
				exit, out, err := runBinary(t, bin, repo, append(args, mode...)...)
				r := decodeGateReport(t, out)
				if len(r.Groups) != 1 || r.Groups[0].Incomplete || len(r.Groups[0].Findings) != 1 {
					t.Fatalf("%v: expected a complete declaration and one finding, got %+v", mode, r.Groups)
				}
				f := r.Groups[0].Findings[0]
				wantExit, wantRoots := 1, 0
				if c.assumed != "" {
					wantExit, wantRoots = 0, 1
				}
				if exit != wantExit || len(f.Assumed) != wantRoots || (len(f.Assumed) == 1 && f.Assumed[0].Name != c.assumed) {
					t.Errorf("%v: exit %d (%s), assumptions %+v, want exit %d with root %q", mode, exit, err, f.Assumed, wantExit, c.assumed)
				}
			}
		})
	}
}

func TestReflexiveEqualityAcrossSourceRoots(t *testing.T) {
	const use = "from shop.lib import rate\n\ndef test_rate():\n    value = rate()\n    assert value == value\n"
	for _, tc := range []struct {
		name  string
		extra map[string]string
		found bool
	}{
		{"single candidate", nil, true},
		{"configured directory", map[string]string{"pytest.ini": "[pytest]\npythonpath = src\n"}, true},
		{"competing candidate", map[string]string{"apps/cart/src/shop/__init__.py": "", "apps/cart/src/shop/lib.py": "def rate(): return float('nan')\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"src/shop/__init__.py": "", "src/shop/lib.py": "def rate(): return True\n", "apps/cart/tests/test_shop.py": use}
			maps.Copy(files, tc.extra)
			r := lossScan(t, nil, files)
			found := false
			for _, f := range findingsForTest(r, "test_rate") {
				if f.Rule.ID != "T404" {
					continue
				}
				found = true
				if len(f.Assumed) != 1 || f.Assumed[0].Name != "src" {
					t.Errorf("expected src search assumption, got %+v", f.Assumed)
				}
			}
			if found != tc.found {
				t.Errorf("reflexive finding=%t, want %t", found, tc.found)
			}
		})
	}
}

const importedComparison = "from shop.lib import rate\ndef test_rate():\n    value = rate()\n    assert value == value\n"

func TestImportWithinRegularPackage(t *testing.T) {
	files := map[string]string{
		"checks/shop/test_sale.py": importedComparison,
		"checks/shop/__init__.py":  "",
		"checks/shop/lib.py":       "def rate(): return True\n",
		"lib/shop/lib.py":          "def rate(): return float('nan')\n",
	}
	if !hasRule(lossScan(t, nil, files), "T404") {
		t.Error("namespace directory displaced a regular package")
	}
	files["lib/shop/__init__.py"] = ""
	if hasRule(lossScan(t, nil, files), "T404") {
		t.Error("two regular packages yielded a definite comparison")
	}
}

func TestImportRootShadow(t *testing.T) {
	const test = "tests/test_shop.py"
	for _, tc := range []struct {
		name, root, rival string
		found             bool
	}{
		{"sole module", "tests/", "", true},
		{"regular package", "tests/", "shop", false},
		{"distinct package", "tests/", "other", true},
		{"ancestor and sibling", "", "lib/shop", false},
		{"ancestor alone", "", "lib/other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{test: importedComparison, tc.root + "shop/lib.py": "def rate(): return True\n"}
			if tc.rival != "" {
				files[tc.rival+"/__init__.py"] = ""
				files[tc.rival+"/lib.py"] = "def rate(): return float('nan')\n"
			}
			found := hasRule(lossScan(t, nil, files), "T404")
			if found != tc.found {
				t.Errorf("reflexive finding=%t, want %t", found, tc.found)
			}
		})
	}
}
