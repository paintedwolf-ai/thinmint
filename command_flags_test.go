package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/test/invariants/cliinterface"
)

func TestCommandOptions(t *testing.T) {
	bin := buildThinmintBinary(t)
	const target = "test_choice.py::test_choice"
	dir := initGitFixture(t, map[string]string{"test_choice.py": "def test_choice():\n    assert True\n"})
	for _, args := range [][]string{
		{"scan", "--diff=false"},
		{"scan", "--entity", "Check"},
		{"languages", "--gate"},
		{"frameworks", "--format", "text"},
		{"rules", "--format", "json", "schema"},
		{"rules", "--by", "question", "test"},
		{"rules", "test", "--by", "entity"},
		{"predicates", "--limit", "1"},
		{"facts", "--format", "markdown", target},
		{"facts", "--workers", "-1", target},
		{"facts", "--entity=", target},
		{"facts", "--fact=", target},
		{"facts", "--entity", "Checkers", target},
		{"facts", "--entity", "Exit", target},
		{"facts", "--fact", "check_kinds", target},
		{"facts", "--fact", "exit_kind", target},
		{"facts", "--entity", "Loop", "--fact", "check_kind", target},
		{"facts", "--diff", "--entity", "Checkers", target, target},
		{"explain", "--rule", "T405", "--workers", "7", target},
		{"explain", "--rule", "T405", "--format", "sarif", target},
		{"explain", "--rule", "T405", "--gate", target},
		{"explain", "--rule", "T405", target, target},
	} {
		if code, out, err := runBinary(t, bin, dir, args...); code != 2 || out != "" || err == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, err)
		}
	}
	for _, tc := range []struct {
		kind, name string
		count      int
	}{
		{"cHeCk", "check_kind", 1},
		{"Loop", "item_iteration", 0},
	} {
		code, out, stderr := runBinary(t, bin, dir, "facts", "--entity", tc.kind, "--fact", tc.name, "--format", "json", target)
		var facts engine.FactReport
		if code != 0 || json.Unmarshal([]byte(out), &facts) != nil || facts.Test != "test_choice" || len(facts.Entities) != tc.count {
			t.Fatalf("facts for %s: exit %d, %s %s", tc.kind, code, out, stderr)
		}
		for _, item := range facts.Entities {
			if !strings.EqualFold(item.Kind, tc.kind) || len(item.Facts) == 0 {
				t.Fatalf("missing facts: %+v", item)
			}
			for _, fact := range item.Facts {
				if fact.Name != tc.name {
					t.Errorf("unexpected fact: %+v", fact)
				}
			}
		}
	}
	for _, args := range [][]string{
		{"rules", "--rule", "T405", "test", "--format", "json"},
		{"rules", "--format", "json", "test", "--rule", "T405"},
	} {
		code, out, stderr := runBinary(t, bin, dir, args...)
		var results engine.ExampleTestReport
		if code != 0 || json.Unmarshal([]byte(out), &results) != nil || results.Passed == 0 || results.Passed != results.Total || len(results.Coverage) != 1 || results.Coverage[0].RuleID != "T405" {
			t.Fatalf("%v: exit %d, %s %s", args, code, out, stderr)
		}
	}
}

func TestUsageErrorSafety(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := t.TempDir()
	code, _, stderr := runBinary(t, bin, dir, "unknown")
	if got := cliinterface.ParseTopLevelHelpCommands(stderr); code != 2 || !slices.Equal(got, cliinterface.ExpectedCommands) {
		t.Fatalf("usage: exit %d, commands %v", code, got)
	}
	for _, args := range [][]string{{"scan", "--bad\n\x1b[2J"}, {"rules", "test", "--bad\n\x1b[2J"}, {"facts", "--format", "bad\n\x1b[2J"}} {
		code, _, stderr := runBinary(t, bin, dir, args...)
		if code != 2 || stderr == "" || strings.ContainsAny(strings.TrimSuffix(stderr, "\n"), "\n\x1b") {
			t.Errorf("unsafe diagnostic for %q: exit %d, %q", args, code, stderr)
		}
	}
}

func TestCommandFindingSelection(t *testing.T) {
	bin := buildThinmintBinary(t)
	dir := initGitFixture(t, map[string]string{
		"test_choice.py": "def test_choice():\n    assert True\n",
		"test_other.py":  "def test_other():\n    assert True\n",
	})
	code, out, stderr := runBinary(t, bin, dir, "scan", "--format", "json", "test_choice.py")
	if code != 0 {
		t.Fatal(stderr)
	}
	r := decodeGateReport(t, out)
	if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
		t.Fatal(out)
	}
	id := r.Groups[0].Findings[0].ID
	for _, args := range [][]string{{id}, {id, "test_choice.py"}, {id, "test_other.py", "test_choice.py"}} {
		code, out, stderr := runBinary(t, bin, dir, append([]string{"explain", "--format", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("%v: %s", args, stderr)
		}
		result := decodeGateReport(t, out)
		if len(result.Groups) != 1 || len(result.Groups[0].Findings) != 1 || result.Groups[0].Findings[0].ID != id {
			t.Fatalf("%v: %s", args, out)
		}
	}
	for _, args := range [][]string{{"explain", id, "test_other.py"}, {"explain", "--rule", r.Groups[0].Findings[0].Rule.ID, id}} {
		if code, out, _ := runBinary(t, bin, dir, args...); code != 2 || out != "" {
			t.Fatalf("%v: exit %d, %s", args, code, out)
		}
	}
}

func TestRulesSubcommandFlagParity(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	spec, ok := cli.Lookup("rules")
	if !ok {
		t.Fatal("missing rules command spec")
	}
	specBySub := map[string][]cli.FlagSpec{}
	helpBySub := map[string]map[string]string{}
	for _, sub := range []string{"test", "reference"} {
		key := "rules " + sub
		specBySub[key] = spec.Options([]string{sub})
		out, err := exec.Command(bin, "rules", sub, "--help").CombinedOutput()
		if err != nil {
			t.Fatalf("thinmint rules %s --help failed: %v\n%s", sub, err, string(out))
		}
		helpBySub[key] = cliinterface.ParseHelpFlags(string(out))
	}
	for _, msg := range cliinterface.CheckCommandFlagParity(specBySub, helpBySub) {
		t.Error(msg)
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"rules", "reference", "--format", "json"},
		{"rules", "--format", "json", "reference"},
		{"rules", "reference", "--rule", "NO_SUCH_RULE"},
		{"rules", "--rule", "NO_SUCH_RULE", "reference"},
		{"rules", "test", "--rule", "NO_SUCH_RULE"},
		{"rules", "--rule", "NO_SUCH_RULE", "test"},
	} {
		if code, out, stderr := runBinary(t, bin, dir, args...); code == 0 || out != "" || stderr == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
	// Verify --rule selects actual rule-specific facts with nonempty registered surface IDs in both placements.
	knownSurfaces := map[string]bool{}
	for _, s := range language.Surfaces() {
		knownSurfaces[s.Name] = true
	}
	shownFacts := func(args ...string) (string, map[string][]string) {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, args...)
		if code != 0 || stderr != "" || out == "" {
			t.Fatalf("%v: exit %d, stderr=%q", args, code, stderr)
		}
		got := map[string][]string{}
		for _, line := range strings.Split(out, "\n") {
			rest, ok := strings.CutPrefix(line, "- `")
			if !ok || !strings.HasSuffix(line, "]") {
				continue
			}
			paren := strings.IndexByte(rest, '(')
			open := strings.LastIndexByte(line, '[')
			if paren <= 0 || open < 0 {
				continue
			}
			_, rawList, ok := strings.Cut(line[open+1:len(line)-1], ":")
			if !ok {
				continue
			}
			var surfaces []string
			for _, tok := range strings.Split(rawList, ",") {
				id := strings.TrimSpace(tok)
				if id != "" && knownSurfaces[id] {
					surfaces = append(surfaces, id)
				}
			}
			if len(surfaces) > 0 {
				got[rest[:paren]] = surfaces
			}
		}
		return out, got
	}
	refA1, setA := shownFacts("rules", "reference", "--rule", "T405")
	refA2, _ := shownFacts("rules", "--rule", "T405", "reference")
	if refA1 != refA2 {
		t.Error("prefix and suffix --rule T405 outputs differ for rules reference")
	}
	if len(setA["empty_value"]) == 0 || len(setA["true_literal"]) == 0 || len(setA["accepts"]) != 0 {
		t.Errorf("rules reference --rule T405 shown surfaces mismatch: empty_value=%v true_literal=%v accepts=%v", setA["empty_value"], setA["true_literal"], setA["accepts"])
	}
	refB1, setB := shownFacts("rules", "reference", "--rule", "T306")
	refB2, _ := shownFacts("rules", "--rule", "T306", "reference")
	if refB1 != refB2 {
		t.Error("prefix and suffix --rule T306 outputs differ for rules reference")
	}
	if len(setB["accepts"]) == 0 || len(setB["empty_value"]) != 0 || len(setB["true_literal"]) != 0 {
		t.Errorf("rules reference --rule T306 shown surfaces mismatch: accepts=%v empty_value=%v true_literal=%v", setB["accepts"], setB["empty_value"], setB["true_literal"])
	}
}

type referenceGroup struct {
	Key     string
	Entries []string
}

func parseReferenceGroups(doc string) []referenceGroup {
	var groups []referenceGroup
	for _, line := range strings.Split(doc, "\n") {
		if key, ok := strings.CutPrefix(line, "## "); ok {
			groups = append(groups, referenceGroup{Key: strings.TrimSpace(key)})
			continue
		}
		if len(groups) == 0 {
			continue
		}
		rest, ok := strings.CutPrefix(line, "- `")
		if !ok {
			continue
		}
		end := strings.IndexByte(rest, '`')
		if end <= 0 {
			continue
		}
		token := rest[:end]
		if paren := strings.IndexByte(token, '('); paren > 0 {
			token = token[:paren]
		}
		groups[len(groups)-1].Entries = append(groups[len(groups)-1].Entries, token)
	}
	return groups
}

func compareReferenceGroups(got, want []referenceGroup, checkKeys bool) error {
	if len(got) != len(want) {
		return fmt.Errorf("group count = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if checkKeys && got[i].Key != want[i].Key {
			return fmt.Errorf("group %d key = %q, want %q", i, got[i].Key, want[i].Key)
		}
		seen := make(map[string]bool, len(got[i].Entries))
		for _, e := range got[i].Entries {
			if seen[e] {
				return fmt.Errorf("group %d (%q): duplicate entry %q", i, got[i].Key, e)
			}
			seen[e] = true
		}
		if !slices.Equal(got[i].Entries, want[i].Entries) {
			return fmt.Errorf("group %d (%q): entries = %v, want %v", i, got[i].Key, got[i].Entries, want[i].Entries)
		}
	}
	return nil
}

func TestRulesReferenceOrdering(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	dir := t.TempDir()

	runOK := func(args ...string) string {
		t.Helper()
		code, out, stderr := runBinary(t, bin, dir, args...)
		if code != 0 || stderr != "" || out == "" {
			t.Fatalf("%v: exit %d, stderr=%q, stdout len=%d", args, code, stderr, len(out))
		}
		return out
	}

	defOut := runOK("rules", "reference")
	entitySuffix := runOK("rules", "reference", "--by", "entity")
	entityPrefix := runOK("rules", "--by", "entity", "reference")
	questionSuffix := runOK("rules", "reference", "--by", "question")
	questionPrefix := runOK("rules", "--by", "question", "reference")

	if entitySuffix != defOut || entityPrefix != defOut {
		t.Fatalf("explicit --by entity output differs from default rules reference")
	}
	if questionSuffix != questionPrefix {
		t.Fatalf("prefix and suffix --by question outputs differ")
	}
	if questionSuffix == defOut {
		t.Fatalf("--by question output unexpectedly identical to default entity ordering")
	}

	reg := engine.Registry()
	wantEntity := []referenceGroup{
		{Entries: slices.Sorted(maps.Keys(reg.Scopes))},
		{Entries: slices.Sorted(maps.Keys(reg.Fields))},
		{Entries: slices.Sorted(maps.Keys(reg.Choices))},
		{Entries: slices.Sorted(maps.Keys(reg.Facts))},
		{Entries: slices.Sorted(maps.Keys(reg.Witnesses))},
	}
	gotEntity := parseReferenceGroups(defOut)
	if err := compareReferenceGroups(gotEntity, wantEntity, false); err != nil {
		t.Fatalf("entity reference projection mismatch: %v", err)
	}
	seenKeys := map[string]bool{}
	for i, g := range gotEntity {
		if g.Key == "" || seenKeys[g.Key] {
			t.Fatalf("entity group %d has empty or duplicate heading %q", i, g.Key)
		}
		seenKeys[g.Key] = true
	}

	byQ := map[string][]string{}
	for name := range reg.Facts {
		q := "Other facts"
		if meta, ok := reg.FactDocs[name]; ok && meta.Question != "" {
			q = meta.Question
		}
		byQ[q] = append(byQ[q], name)
	}
	var wantQuestion []referenceGroup
	for _, q := range slices.Sorted(maps.Keys(byQ)) {
		entries := byQ[q]
		slices.Sort(entries)
		wantQuestion = append(wantQuestion, referenceGroup{Key: q, Entries: entries})
	}
	gotQuestion := parseReferenceGroups(questionSuffix)
	if err := compareReferenceGroups(gotQuestion, wantQuestion, true); err != nil {
		t.Fatalf("question reference projection mismatch: %v", err)
	}

	// Prove the structural projection distinguishes misgrouped, missing, duplicate, and shuffled entries.
	cloneGroups := func(src []referenceGroup) []referenceGroup {
		out := make([]referenceGroup, len(src))
		for i, g := range src {
			out[i] = referenceGroup{Key: g.Key, Entries: slices.Clone(g.Entries)}
		}
		return out
	}
	if len(gotQuestion) < 2 {
		t.Fatalf("expected at least 2 question groups, got %d", len(gotQuestion))
	}
	misgrouped := cloneGroups(gotQuestion)
	moved := misgrouped[0].Entries[0]
	misgrouped[0].Entries = misgrouped[0].Entries[1:]
	misgrouped[1].Entries = append(misgrouped[1].Entries, moved)
	if err := compareReferenceGroups(misgrouped, wantQuestion, true); err == nil {
		t.Error("projection failed to reject misgrouped fact")
	}

	missing := cloneGroups(gotQuestion)
	missing[0].Entries = missing[0].Entries[1:]
	if err := compareReferenceGroups(missing, wantQuestion, true); err == nil {
		t.Error("projection failed to reject missing fact")
	}

	duplicate := cloneGroups(gotQuestion)
	duplicate[0].Entries = append(duplicate[0].Entries, duplicate[0].Entries[0])
	if err := compareReferenceGroups(duplicate, wantQuestion, true); err == nil {
		t.Error("projection failed to reject duplicate fact")
	}

	swappedKeys := cloneGroups(gotQuestion)
	swappedKeys[0].Key, swappedKeys[1].Key = swappedKeys[1].Key, swappedKeys[0].Key
	if err := compareReferenceGroups(swappedKeys, wantQuestion, true); err == nil {
		t.Error("projection failed to reject swapped group headings")
	}

	shuffled := cloneGroups(gotQuestion)
	swapped := false
	for i := range shuffled {
		if len(shuffled[i].Entries) >= 2 {
			shuffled[i].Entries[0], shuffled[i].Entries[1] = shuffled[i].Entries[1], shuffled[i].Entries[0]
			swapped = true
			break
		}
	}
	if !swapped {
		t.Fatal("expected at least one question group with >= 2 facts")
	}
	if err := compareReferenceGroups(shuffled, wantQuestion, true); err == nil {
		t.Error("projection failed to reject shuffled fact order")
	}

	for _, args := range [][]string{
		{"rules", "reference", "--by", "invalid"},
		{"rules", "--by", "invalid", "reference"},
	} {
		if code, out, stderr := runBinary(t, bin, dir, args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("%v: exit %d, stdout=%q stderr=%q", args, code, out, stderr)
		}
	}
}
