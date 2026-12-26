package main

import "testing"

func TestImportRootGate(t *testing.T) {
	bin := buildThinmintBinary(t)
	const project = "[project]\nname='shop'\nversion='1.0'\n"
	const text = "[tool.example]\ndescription=\"\"\"\n[project]\n\"\"\"\n"
	for _, c := range []struct {
		name, root, test, manifest string
		assumed                    bool
	}{
		{"own", "", "test_shop.py", project, false},
		{"conventional", "src/", "tests/test_shop.py", project, false},
		{"ancestor", "", "tests/test_shop.py", project, true},
		{"tool data", "", "tests/test_shop.py", text, true},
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
				want := 1
				if c.assumed {
					want = 0
				}
				if exit != want || (len(f.Assumed) != 0) != c.assumed {
					t.Errorf("%v: exit %d (%s), assumptions %+v", mode, exit, err, f.Assumed)
				}
			}
		})
	}
}
