package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestGateWitnessLimit(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const path = "test_many.py"
	const many = "def test_many():\n"
	checks := func(n int) string { return many + strings.Repeat("    assert True\n", n) }
	repo, rules := gateRepository(t, map[string]string{path: checks(33)})
	scan := func(want int, args ...string) engine.Report {
		t.Helper()
		code, out, stderr := runBinary(t, bin, repo, append([]string{"scan", "--format", "json"}, args...)...)
		if code != want {
			t.Errorf("scan %v exit %d, want %d: %s", args, code, want, stderr)
		}
		return decodeGateReport(t, out)
	}
	ack := func(r engine.Report) string {
		t.Helper()
		var b strings.Builder
		b.WriteString("schema: thinmint.ack/v1\nacknowledged:\n")
		for id := range gateFindingPaths(r) {
			fmt.Fprintf(&b, "  - id: %s\n    reason: reviewed\n", id)
		}
		dir := t.TempDir()
		writeGateFiles(t, dir, map[string]string{"ack.yaml": b.String()})
		return filepath.Join(dir, "ack.yaml")
	}
	for _, n := range []int{32, 33} {
		writeGateFiles(t, repo, map[string]string{path: checks(n)})
		r := scan(1, "--gate", "--rules-file", rules)
		if len(gateFindingPaths(r)) != 32 || r.Run.Truncated != n-32 {
			t.Fatalf("%d checks yielded %d findings and %d cuts", n, len(gateFindingPaths(r)), r.Run.Truncated)
		}
		want := 0
		if n > 32 {
			want = 2
		}
		args := []string{"--rules-file", rules, "--acknowledged", ack(r)}
		if got := scan(want, append(args, "--gate")...); len(got.Acknowledged) != 32 || len(got.Groups) != 0 {
			t.Fatalf("%d checks yielded %d acknowledgements and %d groups", n, len(got.Acknowledged), len(got.Groups))
		}
		scan(0, args...)
	}
	advisory := strings.Replace(constantGate, "gate: true", "gate: false", 1)
	other := strings.Replace(constantGate, "GATED", "OTHER", 1)
	other = strings.Replace(other, "check.positive_constant, item", "check.in_uninvoked_region, test, item", 1)
	_, rule, _ := strings.Cut(other, "rules:\n")
	writeGateFiles(t, filepath.Dir(rules), map[string]string{"mixed.yaml": advisory + rule})
	if r := scan(0, "--gate", "--rules-file", filepath.Join(filepath.Dir(rules), "mixed.yaml")); r.Run.Truncated != 1 || len(gateFindingPaths(r)) != 32 {
		t.Fatal("expected only the advisory rule to reach the witness limit")
	}

	writeGateFiles(t, repo, map[string]string{path: checks(33) + "    external()\n"})
	if r := scan(0, "--gate", "--rules-file", rules); r.Run.Unresolved != 1 || r.Run.Truncated == 0 {
		t.Fatal("expected an incomplete declaration with omitted matches")
	}
	writeGateFiles(t, repo, map[string]string{path: checks(33) + "    assert 1\n"})
	scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD")
	writeGateFiles(t, repo, map[string]string{path: checks(1)})
	scan(0, "--gate", "--rules-file", rules, "--changed", "HEAD")
	writeGateFiles(t, repo, map[string]string{path: many + "    assert 1\n"})
	base := scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD")
	if len(base.Groups) != 1 || len(base.Groups[0].Findings) != 1 || !base.Groups[0].Findings[0].BaseUnknown {
		t.Fatalf("expected a match with uncertain base identity: %+v", base.Groups)
	}
	scan(0, "--gate", "--rules-file", rules, "--changed", "HEAD", "--acknowledged", ack(base))

	writeGateFiles(t, repo, map[string]string{"test_a.py": weakTest, "test_b.py": weakTest})
	runGit(t, repo, "add", "test_a.py", "test_b.py")
	if r := scan(1, "--gate", "--rules-file", rules, "--changed", "HEAD", "--limit", "1"); r.Run.OmittedGroups != 2 || len(r.Groups) != 1 {
		t.Fatalf("display limit omitted %d groups, showed %d", r.Run.OmittedGroups, len(r.Groups))
	}
	if r := scan(2, "--gate", "--rules-file", rules, "--changed", "HEAD", "--limit", "1", "--acknowledged", ack(scan(0, "--rules-file", rules, "test_a.py", "test_b.py"))); len(r.Acknowledged) != 2 {
		t.Fatal("expected both new findings acknowledged and the unresolved base comparison retained")
	}
}
