package query

import (
	"strings"
	"testing"
)

func crossOwnerRegistry() Registry {
	r := aboutCompletenessRegistry()
	r.Fields["Test"]["paths"] = "[]Path"
	r.Fields["Test"]["regions"] = "[]Region"
	r.Fields["Path"] = map[string]string{"checks": "[]Check"}
	r.Fields["Region"] = map[string]string{"checks": "[]Check"}
	r.Fields["Case"] = map[string]string{"checks": "[]Check"}
	r.Fields["Family"] = map[string]string{"cases": "[]Case"}
	r.Fields["Change"]["added"] = "[]Check"
	r.Fields["Change"]["removed"] = "[]Check"
	r.Fields["Change"]["values"] = "[]Value"
	r.Scopes["family"] = map[string]string{"family": "Family"}
	r.Witnesses["source_span"] = append(append([]string(nil), r.Witnesses["source_span"]...), "Path", "Region", "Case")
	return r
}

func TestNegatedCompleteAndCrossOwnerUniversalGuards(t *testing.T) {
	reg := crossOwnerRegistry()

	t.Run("negated complete yields Unknown on incomplete test across Eval, EvalRule, and TraceRule", func(t *testing.T) {
		src := `schema: thinmint.rules/v1
predicates:
  - name: p.is_complete
    params: [{t: Test}]
    where:
      complete: [checks, t]
rules:
  - id: NEG1
    title: Direct negated complete
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        not:
          complete: [checks, test]
  - id: NEG2
    title: Predicate-wrapped negated complete
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        not:
          call: [p.is_complete, test]
  - id: POS_CONJ
    title: Conjunction with complete preserves definite False and Unknown
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        all:
          - complete: [checks, test]
          - fact: [weak, c]
`
		plan, err := Compile([]Source{{Name: "neg_complete.yaml", Data: []byte(src)}}, reg)
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}

		weakCheck := &Node{ID: "c1", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
		strongCheck := &Node{ID: "c2", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
		unk := &Node{ID: "u1", Type: "Unknown", Fields: map[string]any{"reach": []*Node{}}}

		completeTest := &Node{ID: "t_ok", Type: "Test", Fields: map[string]any{
			"checks":   []*Node{weakCheck, strongCheck},
			"unknowns": []*Node{},
		}}
		incompleteTest := &Node{ID: "t_unk", Type: "Test", Fields: map[string]any{
			"checks":   []*Node{weakCheck, strongCheck},
			"unknowns": []*Node{unk},
		}}

		fact := func(name string, args []any) Truth {
			switch name {
			case "weak":
				if args[0].(*Node) == weakCheck {
					return True
				}
				return False
			case "unknown_extent":
				if args[0].(*Node) == unk && args[1].(string) == "construct" {
					return True
				}
				return False
			case "testing_handle":
				return False
			}
			return False
		}

		// Incomplete test: NEG1 and NEG2 must produce 0 matches and Unknown > 0 across Eval, EvalRule, and TraceRule.
		evalUnk := plan.Eval("test", map[string]any{"test": incompleteTest}, fact)
		if len(evalUnk.Matches) != 0 || evalUnk.Unknown == 0 {
			t.Fatalf("Eval(incomplete) = %d matches, %d unknown; want 0 matches and >0 unknown", len(evalUnk.Matches), evalUnk.Unknown)
		}
		for _, id := range []string{"NEG1", "NEG2"} {
			res, err := plan.EvalRule(id, "test", map[string]any{"test": incompleteTest}, fact)
			if err != nil {
				t.Fatalf("EvalRule(%s): %v", id, err)
			}
			if len(res.Matches) != 0 || res.Unknown == 0 {
				t.Fatalf("EvalRule(%s, incomplete): got %d matches, %d unknown; want 0 matches and >0 unknown", id, len(res.Matches), res.Unknown)
			}
			tr, err := plan.TraceRule(id, "test", map[string]any{"test": incompleteTest}, fact)
			if err != nil {
				t.Fatalf("TraceRule(%s): %v", id, err)
			}
			if len(tr.Bindings) != 2 || tr.Bindings[0].Truth != Unknown || tr.Bindings[1].Truth != Unknown {
				t.Fatalf("TraceRule(%s, incomplete): want 2 Unknown bindings, got %+v", id, tr.Bindings)
			}
			// Complete test: not(complete) evaluates to definite False.
			trOk, err := plan.TraceRule(id, "test", map[string]any{"test": completeTest}, fact)
			if err != nil {
				t.Fatalf("TraceRule(%s, complete): %v", id, err)
			}
			if len(trOk.Bindings) != 2 || trOk.Bindings[0].Truth != False || trOk.Bindings[1].Truth != False {
				t.Fatalf("TraceRule(%s, complete): want 2 False bindings, got %+v", id, trOk.Bindings)
			}
		}

		// Definite False conjunction: POS_CONJ on incompleteTest gives Unknown on weakCheck
		// and definite False on strongCheck (Kleene 3VL).
		trPos, err := plan.TraceRule("POS_CONJ", "test", map[string]any{"test": incompleteTest}, fact)
		if err != nil {
			t.Fatalf("TraceRule(POS_CONJ): %v", err)
		}
		if len(trPos.Bindings) != 2 || trPos.Bindings[0].Truth != Unknown || trPos.Bindings[1].Truth != False {
			t.Fatalf("TraceRule(POS_CONJ, incomplete): want [Unknown, False], got %+v", trPos.Bindings)
		}
		// Complete test: POS_CONJ gives [True, False].
		trPosOk, err := plan.TraceRule("POS_CONJ", "test", map[string]any{"test": completeTest}, fact)
		if err != nil {
			t.Fatalf("TraceRule(POS_CONJ, complete): %v", err)
		}
		if len(trPosOk.Bindings) != 2 || trPosOk.Bindings[0].Truth != True || trPosOk.Bindings[1].Truth != False {
			t.Fatalf("TraceRule(POS_CONJ, complete): want [True, False], got %+v", trPosOk.Bindings)
		}
	})

	t.Run("cross-owner universal guards enforce completeness for Path, Region, Case, and Change", func(t *testing.T) {
		cases := []struct {
			name    string
			src     string
			wantErr string
		}{
			{
				name:    "unguarded Path.checks none rejected",
				wantErr: "Path.checks requires about: checks",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_PATH_UNGUARDED
    title: t
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.paths
      as: p
      where:
        none:
          from: p.checks
          as: c
          where: { fact: [weak, c] }
`,
			},
			{
				name:    "unguarded Path.checks via predicate rejected",
				wantErr: "Path.checks requires about: checks",
				src: `schema: thinmint.rules/v1
predicates:
  - name: p.path_clean
    params: [{route: Path}]
    where:
      every:
        from: route.checks
        as: c
        where: { fact: [weak, c] }
rules:
  - id: R_PATH_PRED_UNGUARDED
    title: t
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.paths
      as: p
      where:
        call: [p.path_clean, p]
`,
			},
			{
				name:    "change-scope before.paths via predicate guarded only by after rejected",
				wantErr: "Path.checks (before) requires complete: [checks, before]",
				src: `schema: thinmint.rules/v1
predicates:
  - name: p.path_clean
    params: [{route: Path}]
    where:
      none:
        from: route.checks
        as: c
        where: { fact: [weak, c] }
rules:
  - id: R_CHANGE_PATH_WRONG_SIDE
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.paths
      as: p
      where:
        all:
          - complete: [checks, after]
          - call: [p.path_clean, p]
`,
			},
			{
				name:    "change-scope before.paths via predicate guarded by before accepted",
				wantErr: "",
				src: `schema: thinmint.rules/v1
predicates:
  - name: p.path_clean
    params: [{route: Path}]
    where:
      none:
        from: route.checks
        as: c
        where: { fact: [weak, c] }
rules:
  - id: R_CHANGE_PATH_RIGHT_SIDE
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.paths
      as: p
      where:
        all:
          - complete: [checks, before]
          - call: [p.path_clean, p]
`,
			},
			{
				name:    "unguarded Path.checks count rejected",
				wantErr: "Path.checks requires about: checks",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_PATH_COUNT_UNGUARDED
    title: t
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.paths
      as: p
      where:
        compare: [eq, { count: { from: p.checks, as: c, where: { fact: [weak, c] } } }, 0]
`,
			},
			{
				name:    "guarded Path.checks with about: checks accepted",
				wantErr: "",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_PATH_GUARDED
    title: t
    scope: test
    about: checks
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.paths
      as: p
      where:
        none:
          from: p.checks
          as: c
          where: { fact: [weak, c] }
`,
			},
			{
				name:    "unguarded Region.checks rejected",
				wantErr: "Region.checks requires about: checks",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_REGION_UNGUARDED
    title: t
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.regions
      as: r
      where:
        not:
          exists:
            from: r.checks
            as: c
            where: { fact: [weak, c] }
`,
			},
			{
				name:    "guarded Region.checks with about: checks accepted",
				wantErr: "",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_REGION_GUARDED
    title: t
    scope: test
    about: checks
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.regions
      as: r
      where:
        not:
          exists:
            from: r.checks
            as: c
            where: { fact: [weak, c] }
`,
			},
			{
				name:    "Case.checks universal fails closed without Test target",
				wantErr: "Case.checks cannot be guarded for completeness",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_CASE_UNGUARDED
    title: t
    scope: family
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: family.cases
      as: cs
      where:
        every:
          from: cs.checks
          as: c
          where: { fact: [weak, c] }
`,
			},
			{
				name:    "Change.added unguarded rejected",
				wantErr: "Change.added (before) requires complete: [checks, before]",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_CHANGE_ADDED_UNGUARDED
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        not:
          exists:
            from: change.added
            as: a
            where: { fact: [weak, a] }
`,
			},
			{
				name:    "Change.added with only before guard rejected",
				wantErr: "Change.added (after) requires complete: [checks, after]",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_CHANGE_ADDED_ONLY_BEFORE
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, before]
          - not:
              exists:
                from: change.added
                as: a
                where: { fact: [weak, a] }
`,
			},
			{
				name:    "Change.removed with only after guard rejected",
				wantErr: "Change.removed (before) requires complete: [checks, before]",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_CHANGE_REMOVED_ONLY_AFTER
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, after]
          - not:
              exists:
                from: change.removed
                as: r
                where: { fact: [weak, r] }
`,
			},
			{
				name:    "Change.values guarded on both before and after accepted",
				wantErr: "",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_CHANGE_VALUES_BOTH
    title: t
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, before]
          - complete: [checks, after]
          - none:
              from: change.values
              as: v
              where: { fact: [testing_handle, v] }
`,
			},
			{
				name:    "negated complete cannot discharge universal",
				wantErr: "Test.checks requires about: checks",
				src: `schema: thinmint.rules/v1
rules:
  - id: R_NEG_COMPLETE_NO_DISCHARGE
    title: t
    scope: test
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        all:
          - not:
              complete: [checks, test]
          - every:
              from: test.checks
              as: other
              where: { fact: [weak, other] }
`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Compile([]Source{{Name: "cross_owner.yaml", Data: []byte(tc.src)}}, reg)
				if tc.wantErr == "" {
					if err != nil {
						t.Fatalf("Compile(%s) unexpected error: %v", tc.name, err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Compile(%s) err = %v, want substring %q", tc.name, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("Change comparison abstains when either before or after side is incomplete", func(t *testing.T) {
		src := `schema: thinmint.rules/v1
rules:
  - id: CHG_NO_ADDED
    title: No added checks
    scope: change
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: before.checks
      as: c
      where:
        all:
          - complete: [checks, before]
          - complete: [checks, after]
          - not:
              exists:
                from: change.added
                as: a
                where: { fact: [weak, a] }
`
		plan, err := Compile([]Source{{Name: "change_both.yaml", Data: []byte(src)}}, reg)
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}
		c1 := &Node{ID: "c1", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
		addedWeak := &Node{ID: "c2", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
		unk := &Node{ID: "u1", Type: "Unknown", Fields: map[string]any{"reach": []*Node{}}}

		mkTest := func(id string, unknowns []*Node) *Node {
			return &Node{ID: id, Type: "Test", Fields: map[string]any{"checks": []*Node{c1}, "unknowns": unknowns}}
		}
		fact := func(name string, args []any) Truth {
			if name == "weak" {
				if args[0].(*Node) == addedWeak {
					return True
				}
				return False
			}
			if name == "unknown_extent" && args[0].(*Node) == unk && args[1].(string) == "construct" {
				return True
			}
			return False
		}

		// Complete before + complete after + no added -> True.
		chClean := &Node{ID: "ch1", Type: "Change", Fields: map[string]any{"added": []*Node{}}}
		trTrue, err := plan.TraceRule("CHG_NO_ADDED", "change", map[string]any{"before": mkTest("b1", nil), "after": mkTest("a1", nil), "change": chClean}, fact)
		if err != nil || len(trTrue.Bindings) != 1 || trTrue.Bindings[0].Truth != True {
			t.Fatalf("both complete + no added: want True, err=%v bindings=%+v", err, trTrue.Bindings)
		}

		// Incomplete before + complete after -> Unknown (cannot conceal missing check).
		trIncBefore, err := plan.TraceRule("CHG_NO_ADDED", "change", map[string]any{"before": mkTest("b2", []*Node{unk}), "after": mkTest("a2", nil), "change": chClean}, fact)
		if err != nil || len(trIncBefore.Bindings) != 1 || trIncBefore.Bindings[0].Truth != Unknown {
			t.Fatalf("incomplete before: want Unknown, err=%v bindings=%+v", err, trIncBefore.Bindings)
		}

		// Complete before + incomplete after -> Unknown (cannot conceal missing check).
		trIncAfter, err := plan.TraceRule("CHG_NO_ADDED", "change", map[string]any{"before": mkTest("b3", nil), "after": mkTest("a3", []*Node{unk}), "change": chClean}, fact)
		if err != nil || len(trIncAfter.Bindings) != 1 || trIncAfter.Bindings[0].Truth != Unknown {
			t.Fatalf("incomplete after: want Unknown, err=%v bindings=%+v", err, trIncAfter.Bindings)
		}

		// Definite False when addedWeak exists even if after is incomplete (Kleene 3VL).
		chWithAdded := &Node{ID: "ch2", Type: "Change", Fields: map[string]any{"added": []*Node{addedWeak}}}
		trFalse, err := plan.TraceRule("CHG_NO_ADDED", "change", map[string]any{"before": mkTest("b4", nil), "after": mkTest("a4", []*Node{unk}), "change": chWithAdded}, fact)
		if err != nil || len(trFalse.Bindings) != 1 || trFalse.Bindings[0].Truth != False {
			t.Fatalf("definite False with addedWeak: want False, err=%v bindings=%+v", err, trFalse.Bindings)
		}
	})

	t.Run("completeCache computes once per owner under predicate cache pressure, bounds lookups, never caches budget exhaustion, and preserves full trace", func(t *testing.T) {
		src := `schema: thinmint.rules/v1
predicates:
  - name: p.is_weak
    params: [{c: Check}]
    where:
      fact: [weak, c]
rules:
  - id: CACHE_COMPLETE
    title: Cached owner completeness
    scope: test
    about: checks
    severity: low
    claim: cannot_fail
    risk: r
    advice: a
    witness: source_span
    select:
      from: test.checks
      as: c
      where:
        call: [p.is_weak, c]
`
		plan, err := Compile([]Source{{Name: "complete_cache.yaml", Data: []byte(src)}}, reg)
		if err != nil {
			t.Fatalf("Compile: %v", err)
		}

		// Build >512 distinct checks to saturate the 512-entry predicate memo (e.cache),
		// plus 20 benign unknowns on the single Test owner.
		checks := make([]*Node, 520)
		for i := range checks {
			checks[i] = &Node{ID: "c", Type: "Check", Fields: map[string]any{"operands": []*Node{}}}
		}
		unknowns := make([]*Node, 20)
		for i := range unknowns {
			unknowns[i] = &Node{ID: "u", Type: "Unknown", Fields: map[string]any{"reach": []*Node{}}}
		}
		testNode := &Node{ID: "t_many", Type: "Test", Fields: map[string]any{
			"checks":   checks,
			"unknowns": unknowns,
		}}

		extentCalls := 0
		fact := func(name string, args []any) Truth {
			switch name {
			case "weak":
				return True
			case "unknown_extent":
				extentCalls++
				return False
			case "testing_handle":
				return True
			}
			return False
		}

		// EvalRule: matching phase should compute require_complete(checks, testNode) ONCE
		// (20 unknowns * 2 extent checks = 40 calls), plus uncached proof replay for the 32
		// capped matches (32 * 40 = 1280) = 1320 total, NOT 520 * 40 = 20800!
		res, err := plan.EvalRule("CACHE_COMPLETE", "test", map[string]any{"test": testNode}, fact)
		if err != nil {
			t.Fatalf("EvalRule: %v", err)
		}
		if len(res.Matches) != 32 {
			t.Fatalf("EvalRule matches = %d, want 32 (capped)", len(res.Matches))
		}
		if res.Unknown != 0 {
			t.Fatalf("EvalRule unknown = %d, want 0 (completeCache must avoid budget exhaustion under 520-check cache pressure)", res.Unknown)
		}
		if extentCalls > 2000 {
			t.Fatalf("expected single matching-phase completeness walk plus 32 proof replays (<=2000 extent calls), got %d", extentCalls)
		}
		// Proof replay must still record require_complete steps untruncated.
		sawReqStep := false
		for _, st := range res.Matches[0].Proof {
			if st.Op == "require_complete" && st.Truth == True {
				sawReqStep = true
				break
			}
		}
		if !sawReqStep {
			t.Fatalf("proof replay missing require_complete step: %+v", res.Matches[0].Proof)
		}

		// Budget exhaustion must never be cached in completeCache: simulate an exhausted
		// evaluation directly and verify completeCache stays empty, then verify normal
		// evaluation succeeds with True.
		sel := plan.rules["CACHE_COMPLETE"]
		guardExpr := sel.args[1].args[1]
		eLow := evaluation{plan: plan, roots: map[string]any{"test": testNode}, fact: fact, budget: 2}
		defer eLow.release()
		var f frame
		if got := eLow.test(guardExpr, &f); got != Unknown {
			t.Fatalf("budget-starved require_complete = %s, want Unknown", got)
		}
		if len(eLow.completeCache) != 0 {
			t.Fatalf("budget-starved require_complete must not populate completeCache, got %+v", eLow.completeCache)
		}
		eLow.budget = maxVisits
		if got := eLow.test(guardExpr, &f); got != True {
			t.Fatalf("subsequent require_complete with fresh budget = %s, want True", got)
		}
		if len(eLow.completeCache) != 1 {
			t.Fatalf("expected 1 cached owner entry after successful eval, got %d", len(eLow.completeCache))
		}
		// Bounded lookup: a cache hit with budget == 0 must exhaust and return Unknown.
		eLow.budget = 0
		if got := eLow.test(guardExpr, &f); got != Unknown {
			t.Fatalf("cache hit with zero remaining budget = %s, want Unknown (bounded lookup)", got)
		}
	})
}
