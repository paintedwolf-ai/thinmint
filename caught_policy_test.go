package main

import (
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestCaughtWitnessRequiresTheSelectedCheck(t *testing.T) {
	const policy = `schema: thinmint.rules/v1
predicates:
- name: probe.swallows
  params: [{p: Path}, {t: Test}]
  where:
    all:
    - call: [path.successful, t, p]
    - exists:
        from: p.checks
        as: c
        where:
          all:
          - fact: [literal, c.subject]
          - call: [path.caught_assertion, p, c]
rules:
- id: ROUTES
  title: Caught on a route
  scope: test
  about: checks
  severity: high
  claim: admits
  select:
    from: test.paths
    as: route
    where: {call: [probe.swallows, route, test]}
  witness: feasible_path
  risk: A failure can be caught on this route.
  advice: Rethrow the exception.
- id: CHECKS
  title: Caught check
  scope: test
  about: checks
  severity: high
  claim: admits
  select:
    from: test.checks
    as: candidate
    where:
      exists:
        from: test.paths
        as: route
        where:
          all:
          - fact: [contains, route.checks, candidate]
          - call: [probe.swallows, route, test]
  witness: feasible_path
  risk: A failure can be caught.
  advice: Rethrow the exception.
`
	const src = `def test_values(tmp_path):
    try:
        assert False
    except AssertionError:
        pass
    try:
        assert tmp_path.name != "old"
    except AssertionError:
        pass
`
	dir := t.TempDir()
	writeGateFiles(t, dir, map[string]string{"policy.yaml": policy})
	plan, err := compile(filepath.Join(dir, "policy.yaml"), false)
	if err != nil {
		t.Fatal(err)
	}
	repo := newIdentityRepo(t, map[string]string{"test_data.py": src})
	repo.plan = plan
	r := repo.scan(engine.Options{})
	// Both routes prove the first failure. The second assertion is on both
	// paths but is not the literal assertion identified by the proof.
	if len(findingIDs(r, "ROUTES")) != 2 || len(findingIDs(r, "CHECKS")) != 1 {
		t.Fatalf("routes=%v checks=%v", findingIDs(r, "ROUTES"), findingIDs(r, "CHECKS"))
	}
	f := findRuleFinding(r, "CHECKS")
	if f.Span.Line != 3 {
		t.Fatalf("blamed check at %d", f.Span.Line)
	}
	requireCaughtWitness(t, *f, 2, 4)
}
