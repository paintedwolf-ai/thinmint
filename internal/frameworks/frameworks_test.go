package frameworks

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func tables(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{"checks": {Mode: fs.ModeDir | 0o755}, "lifecycle": {Mode: fs.ModeDir | 0o755}}
	for name, text := range files {
		if text != "" {
			out[name] = &fstest.MapFile{Data: []byte(text)}
		}
	}
	return out
}

func TestLoad(t *testing.T) {
	t.Parallel()
	const head = "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nnames:\n"
	for _, c := range []struct{ name, checks, lifecycle, err string }{
		{"rows", head + "  eq: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}, {tolerance: 2, type: real}]}", head + "  T: {registers: test, by: call}", ""},
		{"matcher without a kind", head + "  that: {effect: check, operands: [{matcher: 1}]}", "", ""},
		{"check without meaning", head + "  eq: {effect: check}", "", "a check needs a kind"},
		{"unknown kind", head + "  eq: {effect: check, kind: equals}", "", `"equals" is not one of equal`},
		{"lifecycle field in a check table", head + "  eq: {effect: check, kind: equal, registers: test}", "", `unknown key "registers"`},
		{"two roles", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, message: 1}]}", "", "an operand has one role"},
		{"how operands are read", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, pattern: true}, {handler: 1, refers: declaration}, {message: 2, format: go_string}]}", "", ""},
		{"unknown codec", head + "  eq: {effect: check, kind: equal, operands: [{message: 2, format: printf}]}", "", `no codec "printf"`},
		{"applied rest", head + "  eq: {effect: check, use: must_fail, subject: {rest: 1, applied: true}}", "", "only an argument can be applied"},
		{"two bindings", strings.Replace(head, "{import: m}", "{import: m, chain: c}", 1) + "  eq: {effect: check, kind: equal}", "", "one way to reach the table"},
		{"unknown surface", strings.Replace(head, "[go]", "[cobol]", 1) + "  eq: {effect: check, kind: equal}", "", `there is no surface "cobol"`},
		{"hook without a time", "", head + "  Setup: {registers: hook, by: call}", "a hook needs when"},
		{"convention without parts", "", head + "  T: {registers: test, by: convention}", "by: convention needs a convention"},
		{"like nothing", head + "  eq: {effect: check, kind: equal}\nlike: b", "", `no table before this one describes "b"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := load(tables(map[string]string{"checks/a.yaml": c.checks, "lifecycle/a.yaml": c.lifecycle}), ".")
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("got error %v, want %q", err, c.err)
			}
		})
	}
}

func TestLikeRestatesOnlyWhatDiffers(t *testing.T) {
	t.Parallel()
	s, err := load(tables(map[string]string{
		"checks/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{import: a}]\nnames:\n  snap: {effect: check, kind: snapshot, failure: record}\n  eq: {effect: check, kind: equal}\n",
		"checks/b.yaml": "framework: b\nsurfaces: [go]\nbind: [{import: b}]\nlike: a\nnames:\n  snap: {failure: throw}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	a, b := s.Tables()[0].Checks, s.Tables()[1].Checks
	if a["snap"].Failure != "record" || b["snap"].Failure != "throw" || b["snap"].Kind != Snapshot || b["eq"].Kind != Equal {
		t.Fatalf("got %+v and %+v", a["snap"], b["snap"])
	}
}

func TestNegateIsItsOwnInverse(t *testing.T) {
	t.Parallel()
	for _, name := range Kind("").Values() {
		k := Kind(name)
		if opposite, ok := k.Negate(); ok {
			if back, _ := opposite.Negate(); back != k || opposite == k {
				t.Errorf("%s negates to %s and back to %s", k, opposite, back)
			}
		}
	}
}

func TestNamesForTheResolver(t *testing.T) {
	set, err := load(tables(map[string]string{
		"checks/a.yaml":    "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nnames:\n  eq: {effect: check, kind: equal}\n",
		"lifecycle/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{ambient: true}]\nnames:\n  it: {registers: test, by: call}\n  Fact: {registers: test, by: annotation}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	if !set.Supplies("go", "m", "eq") || set.Supplies("go", "n", "eq") || set.Supplies("go", "m", "it") || set.Supplies("py", "m", "eq") {
		t.Error("Supplies does not follow the import binding and the surface")
	}
	if !set.Ambient("go", "it") || set.Ambient("go", "eq") {
		t.Error("Ambient does not follow the ambient binding")
	}
	if r := set.Registrations("go"); len(r) != 1 || r[0].By != "annotation" {
		t.Errorf("got %d registrations", len(r))
	}
}
