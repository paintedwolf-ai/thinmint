package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A sibling can run after package setup and before the selected test. Keep
// both findings when its only access is a read.
func TestSharedSetup(t *testing.T) {
	const selected = "target_test.go"
	opts := engine.Options{Paths: []string{selected}, Severity: "low", Workers: 2}
	check := func(t *testing.T, r *engine.Report, unreachable bool) {
		t.Helper()
		if r.Run.Tests != 1 || r.Run.Checks != 1 || len(r.Run.Errors) > 0 {
			t.Fatalf("expected only the selected test and its check: %+v", r.Run)
		}
		rules := rulesFor(r, "TestTarget")
		for _, rule := range []string{"T409", "T702"} {
			if slices.Contains(rules, rule) != unreachable {
				t.Errorf("unreachable=%v, target findings %v", unreachable, rules)
			}
		}
	}
	for _, tc := range []struct{ name, decl, seed, guard, read, write string }{
		{"flag", "var ready bool", "ready=true", "if ready {return}", "_ = ready", "ready=false"},
		{"length", "var jobs []int", "jobs=[]int{1}", "for range jobs {return}", "_ = jobs", "jobs=nil"},
		{"field", "type Config struct{ port int }; var cfg *Config", "cfg=&Config{}; cfg.port=1", "if cfg.port == 1 {return}", "_ = cfg.port", "cfg.port=2"},
		{"method", `var ready bool
func (Meter) inspect(){ _ = ready }
func (Meter) clear(){ ready = false }`, "ready=true", "if ready {return}", "m:=Meter{};m.inspect()", "m:=Meter{};m.clear()"},
		{"alias", "var ids []int", "ids=[]int{1}", "if ids[0] == 1 {return}", "other:=ids;_ = other[0]", "other:=ids;other[0]=2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := func(body string) map[string]string {
				out := map[string]string{
					"go.mod":        "module example.com/setup\n",
					"prod.go":       "package setup\ntype Meter struct{}\nfunc Price(n int) int{return n*2}\n",
					"start_test.go": "package setup\nimport \"testing\"\n" + tc.decl + "\nfunc TestMain(m *testing.M){" + tc.seed + "; m.Run()}\n",
					selected:        "package setup\nimport \"testing\"\nfunc TestTarget(t *testing.T){" + tc.guard + "; if Price(3)!=6 { t.Fatal() }}\n",
				}
				if body != "" {
					out["first_test.go"] = "package setup\nimport \"testing\"\nfunc TestFirst(t *testing.T){" + body + ";if Price(2)!=4 {t.Fatal()}}\nfunc reset(){" + tc.write + "}\n"
				}
				return out
			}
			read, write := files(tc.read), files(tc.write)
			check(t, scanRevisionExact(t, read, read, opts), true)
			check(t, scanRevisionExact(t, write, write, opts), false)
			if tc.name == "flag" {
				shadow := files("ready:=false;_ = ready")
				check(t, scanRevisionExact(t, shadow, shadow, opts), true)
				// An unresolved parameter type leaves registration open.
				for _, changed := range []bool{false, true} {
					sibling := files("")
					body := tc.read
					if changed {
						body = tc.write
					}
					sibling["first_test.go"] = "package setup\nfunc TestFirst(t *Missing){" + body + "}\n"
					check(t, scanRevisionExact(t, sibling, sibling, opts), !changed)
				}
				diff := opts
				diff.Base = "HEAD"
				absent, helper := files(""), files("reset()")
				check(t, scanRevisionExact(t, absent, helper, diff), false)
				check(t, scanRevisionExact(t, helper, absent, diff), true)
				check(t, scanRevisionExact(t, write, read, diff), true)
			}
		})
	}
}
