package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func requireCaughtWitness(t *testing.T, f engine.Finding, route, handler int) {
	t.Helper()
	if f.Witness == nil || f.Witness.Type != "feasible_path" {
		t.Fatalf("missing path evidence for %s", f.ID)
	}
	for _, line := range []int{route, handler} {
		if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == f.Span.Path && s.Line == line }) {
			t.Fatalf("check at %d lacks related line %d: %+v", f.Span.Line, line, f.Related)
		}
	}
}

func TestCaughtCheckIdentity(t *testing.T) {
	t.Parallel()
	const start = "def test_result(tmp_path, request):\n"
	const first = "    try:\n        assert tmp_path.name != 'old'\n    except AssertionError:\n        pass\n"
	const second = "    try:\n        assert request.node.name != 'ignored'\n    except AssertionError:\n        pass\n"
	const certain = "    try:\n        assert False\n    except AssertionError:\n        pass\n"
	for _, tc := range []struct {
		name, body string
		lines      []int
	}{
		{"independent catches", first + second, []int{3, 7}},
		{"identical checks", first + first, []int{3, 7}},
		{"both fail unconditionally", certain + certain, []int{3, 7}},
		{"second uncaught", first + "    assert request.node.name != 'ignored'\n", []int{3}},
		{"no successful route", first + "    assert False\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := scanBundledForCaught(t, map[string]string{"test_data.py": start + tc.body})
			var got []int
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T624" {
						requireCaughtWitness(t, f, f.Span.Line-1, f.Span.Line+1)
						got = append(got, f.Span.Line)
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.lines) {
				t.Fatalf("caught checks at %v, want %v", got, tc.lines)
			}
		})
	}
	t.Run("append unrelated check", func(t *testing.T) {
		t.Parallel()
		base := map[string]string{"test_data.py": start + first}
		head := map[string]string{"test_data.py": start + first + "    assert request is not None\n"}
		repo := newIdentityRepo(t, base)
		repo.plan = bundledPlanForTests(t)
		ids := findingIDs(repo.scan(engine.Options{}), "T624")
		if len(ids) != 1 {
			t.Fatalf("expected one caught assertion at base, got %v", ids)
		}
		repo.replace(head)
		r := repo.scan(engine.Options{Base: "HEAD", Rules: []string{"T624"}})
		if !slices.Equal(ids, findingIDs(r, "T624")) || r.BaseUnknown(r.Groups[0], ids[0]) || r.IsNewFinding(r.Groups[0], ids[0]) {
			t.Fatalf("changed identity: %v became %v", ids, findingIDs(r, "T624"))
		}
		ack := repo.scan(engine.Options{Rules: []string{"T624"}, Acknowledgements: acknowledge(ids)})
		if len(ack.Acknowledged) != 1 || len(ack.Groups) != 0 || len(ack.StaleAcknowledgements) != 0 {
			t.Fatalf("acknowledgement lost: %+v", ack.Acknowledged)
		}
		repo.replace(map[string]string{"test_data.py": start + first + second})
		other := repo.scan(engine.Options{Base: "HEAD", Rules: []string{"T624"}, Acknowledgements: acknowledge(ids)})
		f := findRuleFinding(other, "T624")
		if len(other.Acknowledged) != 1 || len(findingIDs(other, "T624")) != 1 || f == nil || f.Span.Line != 7 || !other.IsNewFinding(other.Groups[0], f.ID) {
			t.Fatalf("second catch should remain new after acknowledging the first: %+v", other.Groups)
		}
	})
}

func TestCaughtChecksAgainstUnrelatedChecks(t *testing.T) {
	t.Parallel()
	const block = "    try:\n        assert tmp_path.name != 'old'\n    except AssertionError:\n        pass\n"
	src := "def test_many(tmp_path):\n" + strings.Repeat("    assert tmp_path\n", 24) + strings.Repeat(block, 5)
	repo := newIdentityRepo(t, map[string]string{"test_dense.py": src})
	repo.plan = bundledPlanForTests(t)
	r := repo.scan(engine.Options{Rules: []string{"T624"}})
	if count := len(findingIDs(r, "T624")); count != 5 || r.Run.Truncated != 0 {
		t.Fatalf("got %d caught checks and %d cuts", count, r.Run.Truncated)
	}
}

func TestCaughtLibraryBlock(t *testing.T) {
	t.Parallel()
	const src = "import contextlib\n\ndef test_library():\n    with contextlib.suppress(AssertionError):\n        assert False\n"
	r := scanBundledForCaught(t, map[string]string{"test_library.py": src})
	f := findRuleFinding(r, "T624")
	if f == nil || f.Span.Line != 5 || !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == f.Span.Path && s.Line == 4 }) {
		t.Fatalf("missing check or suppressor: %+v", f)
	}
}

func TestCaughtReturnRequiresLoopEntry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		match bool
	}{
		{"[]", false},
		{"[1]", true},
		{"sys.argv[1:]", true},
		{"rows()", false},
	} {
		for _, saved := range []bool{false, true} {
			src := "from vendorlib import rows\nimport sys\n\ndef test_result():\n"
			input, line := tc.input, 6
			if saved {
				src += "    records = " + input + "\n"
				input, line = "records", 7
			}
			src += "    try:\n        assert False\n    except AssertionError:\n        for row in " + input + ":\n            return\n        raise\n"
			r := scanBundledForCaught(t, map[string]string{"test_rows.py": src})
			var found []int
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T624" {
						requireCaughtWitness(t, f, line-1, line+1)
						found = append(found, f.Span.Line)
					}
				}
			}
			if tc.match && !slices.Equal(found, []int{line}) || !tc.match && len(found) != 0 {
				t.Fatalf("input %s, saved %t: caught checks at %v", tc.input, saved, found)
			}
		}
	}
}
