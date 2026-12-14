package analyze

import (
	"fmt"
	"sort"
	"strings"
)

// Slice describes dependencies visible in the supported assertion grammar.
// Opaque leaves keep their spelling and never count as resolved calls.
type Slice struct {
	Predicates []string `json:"predicates"`
	Calls      []string `json:"calls,omitempty"`
	Depth      int      `json:"call_depth"`
	Unresolved int      `json:"unresolved_leaves"`
}

func (c candidate) slice() Slice {
	var s Slice
	counts := map[string]int{}
	for _, o := range c.observations {
		counts[o.e.name]++
	}
	for name, n := range counts {
		s.Predicates = append(s.Predicates, fmt.Sprintf("%s×%d", name, n))
	}
	sort.Strings(s.Predicates)
	return s
}
func (s *Slice) trace(t term, depth int) {
	switch t.kind {
	case "call":
		depth++
		s.Depth = max(s.Depth, depth)
		s.Calls = append(s.Calls, fmt.Sprintf("%s@%d", t.name, t.at.Line))
		for _, a := range t.args {
			s.trace(a, depth)
		}
	case "", "id":
		s.Unresolved++
	}
}
func (s Slice) String() string {
	out := strings.Join(s.Predicates, ", ")
	if len(s.Calls) > 0 {
		out += fmt.Sprintf(" · depth %d · %s", s.Depth, strings.Join(s.Calls, ", "))
	}
	if s.Unresolved > 0 {
		out += fmt.Sprintf(" · %d unresolved operands", s.Unresolved)
	}
	return out
}
