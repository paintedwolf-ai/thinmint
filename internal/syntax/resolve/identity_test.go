package resolve

import (
	"slices"
	"testing"
)

// An import can stop anywhere in a path, so the place where it stops says
// nothing about what the name refers to.
func TestInComparesFullPaths(t *testing.T) {
	t.Parallel()
	dotted, rooted := style{separator: "."}, style{root: `\`, separator: `\`}
	patch := Identity{Outcome: External, Module: "unittest.mock", Members: []string{"patch"}, style: dotted}
	longer := Identity{Outcome: External, Module: "unittest", Members: []string{"mock", "patch"}, style: dotted}
	bare := Identity{Outcome: External, Members: []string{"PHPUnit", "Framework", "TestCase"}, style: rooted}
	for _, c := range []struct {
		name   string
		id     Identity
		module string
		want   []string
		in     bool
	}{
		{"the import names the module", patch, "unittest.mock", []string{"patch"}, true},
		{"the import stops above the module", longer, "unittest.mock", []string{"patch"}, true},
		{"the module is above the import", patch, "unittest", nil, false},
		{"a name that only starts the same", longer, "unittest.mo", nil, false},
		{"the full name with its root", bare, `\PHPUnit\Framework\TestCase`, []string{}, true},
		{"the full name without its root", bare, `PHPUnit\Framework`, []string{"TestCase"}, true},
		{"nothing is known", Identity{Reason: "a parameter"}, "unittest", nil, false},
	} {
		got, in := c.id.In(c.module)
		if in != c.in || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q %t", c.name, got, in)
		}
	}
	if patch.FullName() != longer.FullName() || bare.FullName() != `\PHPUnit\Framework\TestCase` {
		t.Errorf("full names: %s, %s, %s", patch.FullName(), longer.FullName(), bare.FullName())
	}
}
