// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func testPolicy() Policy {
	return Policy{
		Limits: map[string]Limit{"files": {Warn: 10, Limit: 20}},
		Exceptions: map[string]map[string]Exception{"files": {
			"special":  {Cap: 50, Owner: "core", Reason: "one table per wire type"},
			"outgrown": {Cap: 30, Owner: "core", Reason: "r"},
			"fits":     {Cap: 30, Owner: "core", Reason: "r"},
			"gone":     {Cap: 40, Owner: "core", Reason: "r"},
		}},
	}
}

func touchedOnly(ids ...string) Touched {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return func(_, id string) bool { return set[id] }
}

func kinds(findings []Finding) map[string]Kind {
	out := map[string]Kind{}
	for _, f := range findings {
		out[f.ID] = f.Kind
	}
	return out
}

func TestEvaluateHoldsTouchedArtifactsToAnAbsoluteStandard(t *testing.T) {
	t.Parallel()
	measured := Measurements{"files": {
		"big": 21, "huge_untouched": 500, "warm": 15, "warm_untouched": 15, "small": 5,
		"special": 45, "outgrown": 31, "fits": 20,
	}}
	touched := touchedOnly("big", "warm", "small", "special")
	got := kinds(Evaluate(testPolicy(), measured, touched))
	want := map[string]Kind{
		"big": OverLimit, "warm": OverWarn, "special": Excepted,
		"outgrown": OverCap, "fits": Unneeded, "gone": Vanished,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("finding kinds = %v\nwant %v", got, want)
	}
	failing := map[string]bool{}
	for _, f := range Failures(Evaluate(testPolicy(), measured, touched)) {
		failing[f.ID] = true
	}
	if !reflect.DeepEqual(failing, map[string]bool{"big": true, "outgrown": true, "fits": true, "gone": true}) {
		t.Fatalf("failures = %v, want oversized, outgrown, and stale exceptions", failing)
	}
	if got := Untouched(testPolicy(), measured, touched); !reflect.DeepEqual(got, map[string]int{"files": 1}) {
		t.Fatalf("untouched past limit = %v, want 1", got)
	}
}

func TestEvaluateCarriesTheExceptionReason(t *testing.T) {
	t.Parallel()
	policy := Policy{
		Limits: map[string]Limit{"files": {Warn: 10, Limit: 20}},
		Exceptions: map[string]map[string]Exception{"files": {
			"special":  {Cap: 50, Owner: "core", Reason: "one table per wire type"},
			"outgrown": {Cap: 30, Owner: "core", Reason: "generated dispatch table"},
			"fits":     {Cap: 35, Owner: "core", Reason: "legacy parser"},
			"gone":     {Cap: 40, Owner: "core", Reason: "removed adapter"},
		}},
	}
	measured := Measurements{"files": {"special": 45, "outgrown": 31, "fits": 20}}
	findings := Evaluate(policy, measured, touchedOnly("special"))

	want := map[string]Finding{
		"special": {
			Category: "files",
			ID:       "special",
			Kind:     Excepted,
			Measured: 45,
			Bound:    50,
			Reason:   "one table per wire type",
		},
		"outgrown": {
			Category: "files",
			ID:       "outgrown",
			Kind:     OverCap,
			Measured: 31,
			Bound:    30,
			Reason:   "generated dispatch table",
		},
		"fits": {
			Category: "files",
			ID:       "fits",
			Kind:     Unneeded,
			Measured: 20,
			Bound:    20,
			Reason:   "legacy parser",
		},
		"gone": {
			Category: "files",
			ID:       "gone",
			Kind:     Vanished,
			Measured: 0,
			Bound:    40,
			Reason:   "removed adapter",
		},
	}
	if len(findings) != len(want) {
		t.Fatalf("exception finding count = %d (%#v), want %d", len(findings), findings, len(want))
	}
	got := map[string]Finding{}
	for _, f := range findings {
		if prev, dup := got[f.ID]; dup {
			t.Fatalf("duplicate finding for %q: first=%#v second=%#v", f.ID, prev, f)
		}
		got[f.ID] = f
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("exception findings = %#v\nwant %#v", got, want)
	}
}

func TestExceptionChangesNameAddedAndRaisedCaps(t *testing.T) {
	t.Parallel()
	head := testPolicy()
	head.Exceptions["files"]["special"] = Exception{Cap: 60, Owner: "core", Reason: "grew a wire type"}
	head.Exceptions["files"]["added"] = Exception{Cap: 22, Owner: "core", Reason: "new"}
	head.Exceptions["files"]["fits"] = Exception{Cap: 25, Owner: "core", Reason: "lowered"}
	got := ExceptionChanges(testPolicy(), head)
	if len(got) != 2 || got[0].ID != "added" || got[0].Previous != nil || got[1].ID != "special" || *got[1].Previous != 50 || got[1].Measured != 60 {
		t.Fatalf("exception changes = %+v", got)
	}
}

func TestReportCountsGateFailures(t *testing.T) {
	t.Parallel()
	base, head := testPolicy(), testPolicy()
	head.Exceptions["files"]["special"] = Exception{Cap: 60, Owner: "core", Reason: "more fields"}
	head.Exceptions["files"]["added"] = Exception{Cap: 25, Owner: "core", Reason: "new table"}
	for _, tc := range []struct {
		name     string
		findings []Finding
		failures int
	}{
		{"unchanged caps", PolicyChanges(base, base), 0},
		{"new and raised caps", PolicyChanges(base, head), 2},
		{"warnings and allowances", []Finding{{Kind: OverWarn}, {Kind: LegacyDebt}, {Kind: Excepted}}, 0},
		{"violations", []Finding{{Kind: OverLimit}, {Kind: OverCap}, {Kind: LimitWeakened}, {Kind: Unneeded}, {Kind: Vanished}}, 5},
	} {
		blocking := Failures(tc.findings)
		report := NewReport(Suite{}, head, tc.findings, nil, nil)
		if len(blocking) != tc.failures || report.FailureCnt != len(blocking) {
			t.Errorf("%s: %d reported, %d enforced, want %d", tc.name, report.FailureCnt, len(blocking), tc.failures)
		}
	}
}

func TestPolicyChangesRejectsSilentLimitWeakening(t *testing.T) {
	t.Parallel()
	base := Policy{Limits: map[string]Limit{"files": {Warn: 10, Limit: 20}}}
	raisedLimit := Policy{Limits: map[string]Limit{"files": {Warn: 10, Limit: 25}}}
	raisedWarn := Policy{Limits: map[string]Limit{"files": {Warn: 12, Limit: 20}}}
	removedLimit := Policy{Limits: map[string]Limit{"files": {Warn: 10, Limit: 0}}}
	tightened := Policy{Limits: map[string]Limit{"files": {Warn: 8, Limit: 15}}}

	for name, head := range map[string]Policy{
		"raised limit":  raisedLimit,
		"raised warn":   raisedWarn,
		"removed limit": removedLimit,
	} {
		findings := PolicyChanges(base, head)
		if len(Failures(findings)) != 1 || findings[0].Kind != LimitWeakened {
			t.Errorf("%s: got %+v, want 1 limit_weakened failure", name, findings)
		}
	}
	if findings := PolicyChanges(base, tightened); len(findings) != 0 {
		t.Errorf("tightened policy produced unexpected findings: %+v", findings)
	}
}

func TestCategoryWithoutHardLimitOnlyWarns(t *testing.T) {
	t.Parallel()
	policy := Policy{Limits: map[string]Limit{"tests": {Warn: 10}}}
	if err := policy.Validate([]string{"tests"}); err != nil {
		t.Fatalf("warning-only category rejected: %v", err)
	}
	measured := Measurements{"tests": {"long": 5000, "long_untouched": 5000, "short": 5}}
	findings := Evaluate(policy, measured, touchedOnly("long", "short"))
	if got := kinds(findings); !reflect.DeepEqual(got, map[string]Kind{"long": OverWarn}) {
		t.Fatalf("finding kinds = %v, want only a warning", got)
	}
	if failures := Failures(findings); len(failures) != 0 {
		t.Fatalf("a warning-only category failed: %v", failures)
	}
	if got := Untouched(policy, measured, touchedOnly()); len(got) != 0 {
		t.Fatalf("untouched past a limit that does not exist: %v", got)
	}
	if capVal, excepted := policy.Cap("tests", "long"); capVal != 0 || excepted {
		t.Fatalf("cap = %d, %v; want none", capVal, excepted)
	}
	exc := map[string]map[string]Exception{"tests": {"long": {Cap: 6000, Owner: "core", Reason: "r"}}}
	withHardLimit := Policy{
		Limits:     map[string]Limit{"tests": {Warn: 10, Limit: 100}},
		Exceptions: exc,
	}
	if err := withHardLimit.Validate([]string{"tests"}); err != nil {
		t.Fatalf("valid exception with hard limit rejected: %v", err)
	}
	policy.Exceptions = exc
	if err := policy.Validate([]string{"tests"}); err == nil {
		t.Fatal("accepted an exception for a category without a hard limit")
	}
}

func TestValidateRejectsPoliciesThatCannotBeReviewed(t *testing.T) {
	t.Parallel()
	categories := []string{"files"}
	if err := testPolicy().Validate(categories); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Policy){
		"missing limit":           func(p *Policy) { delete(p.Limits, "files") },
		"warn not below limit":    func(p *Policy) { p.Limits["files"] = Limit{Warn: 20, Limit: 20} },
		"unknown category":        func(p *Policy) { p.Limits["other"] = Limit{Warn: 1, Limit: 2} },
		"no warning line":         func(p *Policy) { p.Limits["files"] = Limit{Limit: 20} },
		"negative limit":          func(p *Policy) { p.Limits["files"] = Limit{Warn: 10, Limit: -1} },
		"exception without why":   func(p *Policy) { p.Exceptions["files"]["bare"] = Exception{Cap: 30, Owner: "core"} },
		"exception without owner": func(p *Policy) { p.Exceptions["files"]["noowner"] = Exception{Cap: 30, Reason: "r"} },
		"exception within limit":  func(p *Policy) { p.Exceptions["files"]["small"] = Exception{Cap: 20, Owner: "core", Reason: "r"} },
		"exception for unknown": func(p *Policy) {
			p.Exceptions["other"] = map[string]Exception{"x": {Cap: 99, Owner: "core", Reason: "r"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := testPolicy()
			mutate(&p)
			if err := p.Validate(categories); err == nil {
				t.Fatal("accepted invalid policy")
			}
		})
	}
}

func TestRequireIntegersRejectsTruncatableSizes(t *testing.T) {
	t.Parallel()
	for body, valid := range map[string]bool{
		"limits: {files: {warn: 1, limit: 2}}\nexceptions: {files: {a: {cap: 3, reason: 'x: 1.5'}}}\n": true,
		"limits: {files: {warn: 1, limit: 2.5}}\n":                                                     false,
		"exceptions: {files: {a: {cap: '30', reason: r}}}\n":                                           false,
		"exceptions: {files: {a: {cap: 3e2, reason: r}}}\n":                                            false,
		"base: &b {warn: 1, limit: 2}\nlimits: {files: *b}\n":                                          false,
	} {
		var node yaml.Node
		if err := yaml.Unmarshal([]byte(body), &node); err != nil {
			t.Fatalf("parse %q: %v", body, err)
		}
		if err := RequireIntegers(node.Content[0]); (err == nil) != valid {
			t.Errorf("RequireIntegers(%q) error = %v, want valid=%v", body, err, valid)
		}
	}
}

func TestFailureReportNamesTheRemedy(t *testing.T) {
	t.Parallel()
	suite := Suite{
		Name:       "sample",
		PolicyPath: "policy.yaml",
		Categories: map[string]Category{
			"files": {Unit: "lines", Remedy: "split by responsibility"},
		},
	}
	policy := Policy{
		Limits:     map[string]Limit{"files": {Warn: 10, Limit: 20}},
		Exceptions: map[string]map[string]Exception{"files": {"outgrown": {Cap: 30, Owner: "core", Reason: "r"}}},
	}
	failures := Failures(Evaluate(policy, Measurements{"files": {"big": 21, "outgrown": 31}}, touchedOnly("big")))
	report := FailureReport(suite, failures, func(f Finding) []string { return []string{"source: " + f.ID + ".go"} })
	for _, want := range []string{
		"sample budget: 2 artifact(s)",
		`over_limit: files["big"]`,
		"measured: 21 lines | limit: 20 lines | over by 1",
		"bring it within its limit",
		`over_cap: files["outgrown"]`,
		"exception cap: 30",
		"revisit the reason",
		"source: big.go",
		"remedy: split by responsibility",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
}

func TestChangeSetNamesWhatAChangeTouched(t *testing.T) {
	t.Parallel()
	change := &ChangeSet{
		Lines:   map[string][]int{"pkg/a.go": {10, 11}, "web/new.go": {1, 2}},
		Added:   []string{"web/new.go"},
		Removed: []string{"old/gone.go"},
		Inspect: []string{"docs/big.go", "deep"},
	}
	for name, got := range map[string]bool{
		"edited file":              change.TouchesFile("pkg/a.go"),
		"inspected file":           change.TouchesFile("docs/big.go"),
		"edited lines in range":    change.TouchesLines("pkg/a.go", 5, 10),
		"directory gained a file":  change.TouchesDirectory("web"),
		"directory lost a file":    change.TouchesDirectory("old"),
		"inspected directory tree": change.TouchesDirectory("deep/er"),
	} {
		if !got {
			t.Errorf("%s: not touched", name)
		}
	}
	for name, got := range map[string]bool{
		"unedited file":                change.TouchesFile("pkg/b.go"),
		"edited file, other lines":     change.TouchesLines("pkg/a.go", 12, 40),
		"directory with edits only":    change.TouchesDirectory("pkg"),
		"sibling with a shared prefix": change.TouchesDirectory("deeper"),
	} {
		if got {
			t.Errorf("%s: touched", name)
		}
	}
}
