package main

import (
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A case that passes the new comparison still has to reach the end of the test.
func TestChangedResultConsumers(t *testing.T) {
	base, current := map[string]string{}, map[string]string{}
	type change struct{ rule, consumer string }
	want := map[string]change{}
	for kind, old := range map[string]string{"Exact": "== 2", "Bound": "> 0"} {
		for name, reader := range map[string]string{
			"Divisor": "4 / x", "Remainder": "4 % x", "Later": "4 / x", "Numerator": "x / 2", "Separate": "4 / score(3)",
		} {
			id := kind + name
			dir := strings.ToLower(id) + "/"
			rule := "T501"
			if kind == "Bound" {
				rule = "T653"
			}
			want["Test"+id], want["test_"+strings.ToLower(id)] = change{rule, name}, change{rule, name}
			for cond, files := range map[string]map[string]string{old: base, ">= 0": current} {
				pre, post := "    _ = "+reader+"\n", ""
				if name == "Later" {
					pre, post = post, pre
				}
				files[dir+"prod.go"] = "package score\nfunc score(n int) int { return n+1 }\n"
				files[dir+"prod_test.go"] = "package score\nimport \"testing\"\nfunc Test" + id + "(t *testing.T) {\n    x := score(1)\n" + pre + "    if !(x " + cond + ") { t.Fatal() }\n" + post + "}\n"
				files[dir+"prod.py"] = "def score(n):\n    return n+1\n"
				files[dir+"test_score.py"] = "from prod import score\ndef test_" + strings.ToLower(id) + "():\n    x = score(1)\n" + pre + "    assert x " + cond + "\n" + post
			}
		}
	}
	r := scanRevisionExact(t, base, current, engine.Options{Base: "HEAD", Severity: "low"})
	if r.Run.Tests != len(want) || r.Run.Checks != len(want) || r.Run.Unresolved != 0 {
		t.Fatalf("tests=%d checks=%d unresolved=%d", r.Run.Tests, r.Run.Checks, r.Run.Unresolved)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T501" && f.Rule.ID != "T653" {
				continue
			}
			tc, ok := want[g.Test]
			if !ok || tc.rule != f.Rule.ID || f.Witness == nil || !f.Witness.Validated {
				t.Fatalf("%s: unexpected change %+v", g.Test, f)
			}
			n, err := strconv.Atoi(f.Witness.Value)
			divisor := tc.consumer != "Numerator" && tc.consumer != "Separate"
			if err != nil || n < 0 || divisor && n == 0 || tc.rule == "T501" && n == 2 || tc.rule == "T653" && n != 0 {
				t.Errorf("%s: invalid result %q", g.Test, f.Witness.Value)
			}
			delete(want, g.Test)
		}
	}
	for name, tc := range want {
		if tc.rule == "T501" || tc.consumer == "Numerator" || tc.consumer == "Separate" {
			t.Errorf("%s: missing %s", name, tc.rule)
		}
	}
}
