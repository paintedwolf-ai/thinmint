package main

import (
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestCaughtWitnessRequiresTheSelectedCheck(t *testing.T) {
	t.Parallel()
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
        assert tmp_path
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

func TestCaughtWitnessUsesTheRouteProvingTheExit(t *testing.T) {
	t.Parallel()
	const policy = `schema: thinmint.rules/v1
rules:
- id: RETURN
  title: Early return with a catch on another path
  scope: test
  about: checks
  severity: high
  claim: admits
  select:
    from: test.paths
    as: chosen
    where:
      all:
      - call: [path.early_return, chosen]
      - exists:
          from: test.paths
          as: other
          where:
            all:
            - not: {call: [path.early_return, other]}
            - exists:
                from: other.checks
                as: c
                where: {call: [path.caught_assertion, other, c]}
  witness: feasible_path
  risk: A return can bypass a check.
  advice: Verify both paths.
- id: TWO
  title: Caught on a passing route
  scope: test
  about: checks
  severity: high
  claim: admits
  select:
    from: test.caught_checks
    as: item
    where:
      all:
      - exists:
          from: test.paths
          as: other
          where:
            call: [path.early_return, other]
      - exists:
          from: test.paths
          as: proof
          where:
            all:
            - not: {call: [path.early_return, proof]}
            - call: [path.successful, test, proof]
            - call: [path.caught_assertion, proof, item]
  witness: feasible_path
  risk: A failure can be caught.
  advice: Rethrow the exception.
`
	const first = "    try:\n        assert False\n    except AssertionError:\n        pass\n"
	const branch = "    if tmp_path:\n        return\n"
	dir := t.TempDir()
	writeGateFiles(t, dir, map[string]string{"policy.yaml": policy})
	plan, err := compile(filepath.Join(dir, "policy.yaml"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		line       int
	}{
		{"both routes contain the check", first + branch, 3},
		{"unrelated return", branch + first, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := "def test_choice(tmp_path):\n" + tc.body + "    for item in [1]:\n        assert item\n"
			repo := newIdentityRepo(t, map[string]string{"test_choice.py": src})
			repo.plan = plan
			r := repo.scan(engine.Options{})
			f := findRuleFinding(r, "TWO")
			if f == nil || f.Span.Line != tc.line {
				t.Fatalf("expected caught check at %d, got %+v", tc.line, r.Groups)
			}
			// Only the route proving the caught failure continues through the loop.
			requireCaughtWitness(t, *f, 8, tc.line+1)
			early := findRuleFinding(r, "RETURN")
			if early == nil || early.Span.Line != 2 {
				t.Fatalf("selected return should point to its own first step, got %+v", early)
			}
		})
	}
}
