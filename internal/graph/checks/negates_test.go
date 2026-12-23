package checks

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestDisagreementOnNegation asks every link of every chain. Where the rows that
// can fit do not agree whether it negates, the checks after it must be unknown:
// read either way, one could come out as its opposite.
func TestDisagreementOnNegation(t *testing.T) {
	t.Parallel()
	if n := disagreements(t, load(t)); n == 0 {
		t.Error("the tables nextonly and forrest disagree, and no link was found to")
	}
	disagreements(t, frameworks.Builtin())
}

// disagreements counts the links on whose negation rows disagree, and fails for
// each that is read as if they did not.
func disagreements(t *testing.T, set *frameworks.Set) int {
	t.Helper()
	found, seen := 0, map[string]bool{}
	for _, table := range set.Tables() {
		for _, bind := range table.Bind {
			for name := range table.Checks {
				for _, surface := range table.Surfaces {
					key := surface + " " + bind.Chain + " " + name
					if bind.Chain == "" || seen[key] {
						continue
					}
					seen[key] = true
					for count := range 4 {
						if len(negations(set, surface, bind.Chain, name, count)) < 2 {
							continue
						}
						found++
						if !doubtful(t, set, surface, bind.Chain, name, count) {
							t.Errorf("%s with %d arguments: the rows disagree on negates, and the checks after it do not show it", key, count)
						}
					}
				}
			}
		}
	}
	return found
}

// negations gives what the rows that take this many arguments say of negates.
func negations(set *frameworks.Set, surface, chain, name string, count int) []string {
	var out []string
	for _, table := range set.Tables() {
		if !slices.Contains(table.Surfaces, surface) || !slices.ContainsFunc(table.Bind, func(b frameworks.Binding) bool { return b.Chain == chain }) {
			continue
		}
		for _, row := range table.Checks[name] {
			if row.Takes == nil || row.Takes.Count == nil || slices.Contains(row.Takes.Count, count) {
				out = append(out, row.Negates)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// doubtful reads the link with arguments of no known type, and reports whether
// that leaves the negation of the checks after it, or its own, open.
func doubtful(t *testing.T, set *frameworks.Set, surface, chainName, name string, count int) bool {
	t.Helper()
	m, ok := set.Link(surface, chainName, name)
	if !ok {
		t.Fatalf("%s %s %s: no rows", surface, chainName, name)
	}
	var arguments []draft
	for i := range count {
		arguments = append(arguments, st.Name(fmt.Sprintf("a%d", i)))
	}
	call := st.File(t, st.Surface(t, surface), "x", then(st.Name("x"), "link", arguments...)).Root().One(syntax.PartItems)
	at := links(call)
	r := &reader{names: fake{}, set: set, surface: surface, known: func(syntax.Node) (Held, bool) { return Held{}, false }}
	c := chain{Chain: Chain{state: state{name: chainName}}}
	r.step(&c, at[len(at)-1:], m, nil)
	if len(c.Gaps) > 0 {
		return true // the chain ends here, and nothing after it is read
	}
	if last := c.Steps[len(c.Steps)-1]; last.Row.Effect == "check" {
		return slices.Contains(last.Unknown, "negates")
	}
	var later Step
	c.doubtful(&later)
	return slices.Contains(later.Unknown, "negates") || len(later.Gaps) > 0
}
