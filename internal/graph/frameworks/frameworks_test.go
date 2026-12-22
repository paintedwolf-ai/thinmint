package frameworks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, name, src string) (*Set, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

const soup = `framework: soup
surfaces: [py]
bind:
  - import: soup
names:
  assertSoup: {effect: check, kind: equal, operands: {actual: 0, expected: 1}}
`

func TestUserTableExtendsBuiltins(t *testing.T) {
	s, err := load(t, "soup.yaml", soup)
	if err != nil {
		t.Fatal(err)
	}
	if s.Digest() == Builtin().Digest() {
		t.Fatal("digest ignores the user table")
	}
	tab, _, ok := s.Bound("py", Import, "soup")
	if !ok {
		t.Fatal("soup is not bound")
	}
	if e := tab.Names["assertSoup"]; e.Kind != "equal" || len(e.Roles) != 2 || e.Roles[0] != Actual || e.Roles[1] != Expected {
		t.Fatalf("entry %+v", e)
	}
	if _, _, ok := Builtin().Bound("py", Import, "soup"); ok {
		t.Fatal("builtin tables changed")
	}
	// The same table in JSON loads to the same binding.
	js, err := load(t, "soup.json", `{"framework":"soup","surfaces":["py"],"bind":[{"import":"soup"}],"names":{"assertSoup":{"effect":"check","kind":"equal","operands":{"actual":0,"expected":1}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if tab, _, ok := js.Bound("py", Import, "soup"); !ok || tab.Names["assertSoup"].Kind != "equal" {
		t.Fatal("JSON table differs")
	}
}

// Each malformed table fails with a source location, and its control loads.
func TestTableErrorsCarryLocations(t *testing.T) {
	cases := []struct {
		name, bad, good, want string
	}{
		{"unknown effect", "effect: assert", "effect: check", `unknown effect "assert"`},
		{"unknown kind", "kind: roughly", "kind: equal", `unknown kind "roughly"`},
		{"position out of range", "expected: 16", "expected: 1", "position out of range"},
		{"repeated position", "expected: 0", "expected: 1", "already has role"},
		{"severity", "severity: high", "fatal: true", `unknown field "severity"`},
		{"rule", "rule: T601", "fatal: true", `unknown field "rule"`},
		{"trailing type", "trailing: {money: absolute}", "fatal: true", `unknown argument type "money"`},
		{"trailing meaning", "trailing: {real: loosely}", "fatal: true", `unknown meaning "loosely"`},
	}
	for _, c := range cases {
		entry := "{effect: check, kind: equal, operands: {actual: 0, expected: 1}}"
		switch c.name {
		case "unknown effect", "unknown kind":
			entry = strings.Replace(entry, c.good, c.bad, 1)
		case "position out of range", "repeated position":
			entry = strings.Replace(entry, c.good, c.bad, 1)
		default:
			entry = strings.Replace(entry, "}}", "}, "+c.bad+"}", 1)
		}
		src := strings.Replace(soup, "{effect: check, kind: equal, operands: {actual: 0, expected: 1}}", entry, 1)
		_, err := load(t, "soup.yaml", src)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "soup.yaml:6:") {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	for _, c := range []struct{ name, src, want string }{
		{"duplicate entry", soup + "  assertSoup: {effect: none}\n", "duplicate key"},
		{"no binding", strings.Replace(soup, "bind:\n  - import: soup\n", "bind: []\n", 1), "at least one binding"},
		{"two structures", strings.Replace(soup, "  - import: soup\n", "  - import: soup\n    global: soup\n", 1), "exactly one structure"},
		{"duplicate framework", strings.Replace(soup, "framework: soup", "framework: testify", 1), "already declared"},
		{"label meaning", strings.Replace(soup, "bind:", "labels: {within: loosely}\nbind:", 1), `unknown meaning "loosely"`},
		{"tolerance unit", soup + "  nearSoup: {effect: check, kind: allclose, variant: loosely, operands: {actual: 0, expected: 1, tolerance: 2}}\n", `unknown allclose variant "loosely"`},
		{"taken binding", strings.Replace(soup, "import: soup", "receiver: self", 1), "already belongs to unittest"},
	} {
		if _, err := load(t, "soup.yaml", c.src); err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "soup.yaml:") {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}

// A receiver binding claims unlisted names only under its prefix.
func TestUnlistedNamesNeedThePrefix(t *testing.T) {
	s := Builtin()
	if _, _, e, ok := s.Name("py", Receiver, "self", "assertAlmostEqual"); !ok || e.Kind != "condition" {
		t.Fatalf("prefixed unlisted name: %v %+v", ok, e)
	}
	if _, _, _, ok := s.Name("py", Receiver, "self", "helper"); ok {
		t.Fatal("unprefixed name was claimed")
	}
	if _, _, e, ok := s.Name("py", Receiver, "self", "skipTest"); !ok || e.Effect != Skip {
		t.Fatalf("listed name: %+v", e)
	}
}

func TestDoubleAndWildcardEntries(t *testing.T) {
	valid := `framework: custom-doubles
surfaces: [py]
bind:
  - import: custom_doubles
names:
  Fake: {effect: double, auto_members: true}
  StrictFake: {effect: double}
  ANY_VAL: {effect: wildcard}
`
	s, err := load(t, "doubles.yaml", valid)
	if err != nil {
		t.Fatal(err)
	}
	tab, _, ok := s.Bound("py", Import, "custom_doubles")
	if !ok {
		t.Fatal("custom_doubles not bound")
	}
	if !tab.Names["Fake"].AutoMembers || tab.Names["Fake"].Effect != Double {
		t.Fatalf("Fake entry: %+v", tab.Names["Fake"])
	}
	if tab.Names["StrictFake"].AutoMembers || tab.Names["StrictFake"].Effect != Double {
		t.Fatalf("StrictFake entry: %+v", tab.Names["StrictFake"])
	}
	if tab.Names["ANY_VAL"].Effect != Wildcard {
		t.Fatalf("ANY_VAL entry: %+v", tab.Names["ANY_VAL"])
	}
	bad := strings.Replace(valid, "ANY_VAL: {effect: wildcard}", "ANY_VAL: {effect: wildcard, auto_members: true}", 1)
	if _, err := load(t, "bad.yaml", bad); err == nil || !strings.Contains(err.Error(), "only valid on a double") {
		t.Fatalf("expected auto_members error, got %v", err)
	}
}

func TestObsoleteBareKeyRejected(t *testing.T) {
	obsolete := `framework: custom-bare
surfaces: [py]
bind:
  - import: custom_bare
names:
  called: {effect: interaction, kind: interaction, rest: true, bare: true}
`
	if _, err := load(t, "obsolete.yaml", obsolete); err == nil || !strings.Contains(err.Error(), "bare") {
		t.Fatalf("expected obsolete bare key to be rejected, got %v", err)
	}
}

func TestFailureModeContractAndValidation(t *testing.T) {
	b := Builtin()
	// Grounded recording-only vs throwing checks across built-in tables.
	if tab, _, ok := b.Bound("cpp", Import, "gtest/gtest.h"); !ok {
		t.Fatal("gtest table not bound")
	} else {
		if e := tab.Names["EXPECT_EQ"]; e.FailureMode != FailureRecord {
			t.Fatalf("gtest EXPECT_EQ mode=%q, want %q", e.FailureMode, FailureRecord)
		}
		if e := tab.Names["ASSERT_EQ"]; e.FailureMode != FailureRecord {
			t.Fatalf("gtest ASSERT_EQ mode=%q, want %q", e.FailureMode, FailureRecord)
		}
	}
	if tab, _, ok := b.Bound("swift", Import, "XCTest"); !ok {
		t.Fatal("xctest table not bound")
	} else {
		if e := tab.Names["XCTAssertEqual"]; e.FailureMode != FailureRecord {
			t.Fatalf("XCTAssertEqual mode=%q, want %q", e.FailureMode, FailureRecord)
		}
		if e := tab.Names["XCTUnwrap"]; e.FailureMode != FailureRecordThrow {
			t.Fatalf("XCTUnwrap mode=%q, want %q", e.FailureMode, FailureRecordThrow)
		}
	}
	if tab, _, ok := b.Bound("swift", Import, "Testing"); !ok {
		t.Fatal("swift-testing table not bound")
	} else {
		if e := tab.Names["expect"]; e.FailureMode != FailureRecord {
			t.Fatalf("swift-testing expect mode=%q, want %q", e.FailureMode, FailureRecord)
		}
		if e := tab.Names["require"]; e.FailureMode != FailureRecordThrow {
			t.Fatalf("swift-testing require mode=%q, want %q", e.FailureMode, FailureRecordThrow)
		}
	}
	if tab, _, ok := b.Bound("py", Import, "unittest"); !ok {
		t.Fatal("unittest table not bound")
	} else if e := tab.Names["assertEqual"]; e.FailureMode != FailureThrow {
		t.Fatalf("unittest assertEqual mode=%q, want %q", e.FailureMode, FailureThrow)
	}

	// Reject unknown failure_mode values with source locations.
	badTable := `framework: bad-mode
failure_mode: panic
surfaces: [py]
bind:
  - import: bad_mode
names:
  check_it: {effect: check, kind: predicate, operands: {actual: 0}}
`
	if _, err := load(t, "bad-mode.yaml", badTable); err == nil || !strings.Contains(err.Error(), "unknown failure_mode") {
		t.Fatalf("expected unknown failure_mode error, got %v", err)
	}
}
