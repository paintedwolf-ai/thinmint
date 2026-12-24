package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestAcknowledgedOperationInputs(t *testing.T) {
	bin := buildThinmintBinary(t)
	scan := binaryScanner(t, bin)
	const policy = `schema: thinmint.rules/v1
rules:
  - id: LOST
    title: Lost result
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    select:
      from: test.operations
      as: item
      where:
        all:
          - fact: [production, item]
          - call: [effect.killed, test, item]
    witness: effect_trace
    risk: The operation result was overwritten.
    advice: Check the original result.
`
	for _, lang := range []struct{ file, lib, body, header, stmt, end string }{
		{"test_setup.py", "lib.py", "def bump(n): return n+1\n", "from lib import bump\n\ndef test_setup():\n", "    %[1]c = bump(%[2]c)\n    %[1]c = 2\n    assert %[1]c == 2\n", ""},
		{"setup_test.go", "lib.go", "package p\nfunc bump(n int) int {return n+1}\n", "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n", "    %[1]c := bump(%[2]c)\n    %[1]c = 2\n    if %[1]c != 2 {t.Fatal()}\n", "}\n"},
	} {
		t.Run(lang.file, func(t *testing.T) {
			render := func(order string) string {
				src := lang.header
				for _, c := range order {
					arg := c
					if c == '8' {
						arg = '1'
					}
					src += fmt.Sprintf(lang.stmt, 'a'+c-'0', arg)
				}
				return src + lang.end
			}
			dir := initGitFixture(t, map[string]string{lang.file: render("19"), lang.lib: lang.body, "policy.yaml": policy})
			args := []string{"--rules-file", "policy.yaml"}
			ids := func() map[int]string {
				out := map[int]string{}
				for _, g := range scan(dir, args...).Groups {
					for _, f := range g.Findings {
						out[f.Span.Line] = f.ID
					}
				}
				return out
			}
			acknowledge := func(id string) {
				writeGateFiles(t, dir, map[string]string{"ack.yaml": "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + id + "\n    reason: deliberate\n"})
			}
			base := ids()
			if len(base) != 2 || base[4] == "" || base[7] == "" || base[4] == base[7] {
				t.Fatalf("expected distinct operations, got %v", base)
			}
			acknowledge(base[4])
			for _, tc := range []struct {
				order            string
				ack, other, exit int
			}{{"9", 0, 4, 0}, {"719", 7, 10, 1}, {"91", 7, 4, 0}, {"79", 0, 7, 1}} {
				writeGateFiles(t, dir, map[string]string{lang.file: render(tc.order)})
				got := ids()
				if len(got) != len(tc.order) || got[tc.other] != base[7] {
					t.Errorf("%s: surviving operation changed identity: %v, base %v", tc.order, got, base)
				}
				rep := scan(dir, "--rules-file", "policy.yaml", "--acknowledged", "ack.yaml")
				if tc.ack == 0 && len(rep.Acknowledged) != 0 || tc.ack > 0 && (len(rep.Acknowledged) != 1 || rep.Acknowledged[0].Span.Line != tc.ack) {
					t.Errorf("%s: acknowledgement moved: %v", tc.order, rep.Acknowledged)
				}
				code, out, err := runBinary(t, bin, dir, "scan", "--rules-file", "policy.yaml", "--gate", "--acknowledged", "ack.yaml", "--changed", "HEAD")
				if code != tc.exit {
					t.Errorf("%s: gate exit %d, want %d: %s %s", tc.order, code, tc.exit, out, err)
				}
			}
			// Both calls now take the same input but write distinct locals.
			writeGateFiles(t, dir, map[string]string{lang.file: render("18")})
			repeated := ids()
			if len(repeated) != 2 || repeated[4] == repeated[7] || repeated[4] == base[4] {
				t.Fatalf("ambiguous identities: %v", repeated)
			}
			acknowledge(repeated[4])
			for _, tc := range []struct {
				source string
				want   int
			}{{"\n" + render("18"), 1}, {render("81"), 0}, {render("8"), 0}} {
				writeGateFiles(t, dir, map[string]string{lang.file: tc.source})
				if got := scan(dir, "--rules-file", "policy.yaml", "--acknowledged", "ack.yaml").Acknowledged; len(got) != tc.want {
					t.Errorf("acknowledgements %v, want %d for %s", got, tc.want, tc.source)
				}
			}
		})
	}
}

func TestAcknowledgedLoopInputs(t *testing.T) {
	const lib = `import sys
def fetch(): return sys.argv[1:]
def search(): return sys.argv[2:]
def items(): return ["a", "b"]
def labels(): return ["b", "a"]
COLORS = {"a":"red","b":"blue"}
def pick(k): return COLORS[k]
`
	render := func(changed bool) string {
		src := "from lib import fetch,search,items,labels,pick\n\n"
		get, keys := "fetch", "items"
		if changed {
			get, keys = "search", "labels"
		}
		return src + "def test_items():\n    rows = " + get + "()\n    for row in rows:\n        assert row\n\ndef test_pick():\n    for key in " + keys + "():\n        value = pick(key)\n        assert value in ['red', 'blue']\n"
	}
	dir := initGitFixture(t, map[string]string{"lib.py": lib, "test_flow.py": render(false)})
	scan := binaryScanner(t, buildThinmintBinary(t))
	var skip strings.Builder
	skip.WriteString("schema: thinmint.ack/v1\nacknowledged:\n")
	args := []string{"--rule", "T309", "--rule", "T621"}
	ids := map[string]string{}
	for _, g := range scan(dir, args...).Groups {
		for _, f := range g.Findings {
			ids[f.Rule.ID] = f.ID
			fmt.Fprintf(&skip, "  - id: %s\n    reason: deliberate\n", f.ID)
		}
	}
	if ids["T309"] == "" || ids["T621"] == "" {
		t.Fatalf("missing loop or zero-iteration path: %v", ids)
	}
	writeGateFiles(t, dir, map[string]string{"ack.yaml": skip.String()})
	args = append(args, "--acknowledged", "ack.yaml")
	if got := scan(dir, args...).Acknowledged; len(got) != 2 {
		t.Fatalf("expected two acknowledged subjects, got %v", got)
	}
	writeGateFiles(t, dir, map[string]string{"test_flow.py": render(true)})
	rep := scan(dir, args...)
	if len(rep.Acknowledged) != 0 {
		t.Errorf("acknowledged changed loop source: %v", rep.Acknowledged)
	}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			delete(ids, f.Rule.ID)
		}
	}
	if len(ids) != 0 {
		t.Errorf("changed subjects not visible: %v", ids)
	}
}
