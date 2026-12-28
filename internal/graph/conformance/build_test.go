package conformance_test

import "testing"

func TestUnsettledBuildSelection(t *testing.T) {
	for _, value := range []string{"false", "true"} {
		goBody := "package shop\nimport \"testing\"\nconst linux = " + value + "\nfunc TestCost(t *testing.T) { t.Error(\"failed\") }"
		for file, src := range map[string]string{
			"shop_test.go":       "//go:build linux\n\n" + goBody,
			"shop_linux_test.go": goBody,
			"src/lib.rs":         "const SWITCH: bool = " + value + ";\n#[cfg(SWITCH)]\n#[test] fn cost(){ assert!(true); }",
		} {
			files := map[string]string{file: src}
			if file == "src/lib.rs" {
				files["Cargo.toml"] = "[package]\nname='shop'\nedition='2021'\n"
			} else {
				files["go.mod"] = "module example.com/shop\n"
			}
			g := lowered(t, files)
			if g.Skipped || !g.MaySkip || len(g.Paths) != 2 {
				t.Errorf("%s constant %s: skipped=%v may skip=%v paths=%d", file, value, g.Skipped, g.MaySkip, len(g.Paths))
			}
			for _, p := range g.Paths {
				if p.Guard == nil || !p.Guard.Unknown || p.Guard.Path != file || p.Guard.Line >= g.Line {
					t.Errorf("%s constant %s: missing build guard at source: %+v", file, value, p.Guard)
				}
			}
		}
	}
}

func TestBuildAndRuntimeGuards(t *testing.T) {
	for _, value := range []string{"false", "true"} {
		for _, c := range []struct {
			statement          string
			checked, unchecked bool
		}{
			{"#[cfg(SWITCH)] assert!(true);", true, true},
			{"#[cfg(all(test, not(SWITCH)))] assert!(true);", true, true},
			{"#[cfg(any(test, SWITCH))] assert!(true);", true, false},
			{"#[cfg(all())] assert!(true);", true, false},
			{"#[cfg(any())] assert!(true);", false, true},
			{"if SWITCH {assert!(true);}", value == "true", value == "false"},
		} {
			src := "const SWITCH: bool = " + value + ";\n#[test] fn cost() {\n" + c.statement + " }"
			g := lowered(t, map[string]string{"Cargo.toml": "[package]\nname='shop'\nedition='2021'\n", "src/lib.rs": src})
			var checked, unchecked bool
			for _, p := range g.Paths {
				checked = checked || len(p.Checks) > 0
				unchecked = unchecked || len(p.Checks) == 0
				if p.Unknown != (c.checked && c.unchecked) {
					t.Errorf("%s with %s: unknown path=%v", c.statement, value, p.Unknown)
				}
			}
			if checked != c.checked || unchecked != c.unchecked {
				t.Errorf("%s with %s: checked=%v unchecked=%v", c.statement, value, checked, unchecked)
			}
		}
	}
}
