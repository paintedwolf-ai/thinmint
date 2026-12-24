package conformance_test

import (
	"slices"
	"testing"
)

// A comparison with a known length leaves exactly one way through the guard.
// When the length can vary, neither successor should disappear.
func TestLengthCondition(t *testing.T) {
	goCase := func(before, guard string) map[string]string {
		return golang(`import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestRows(t *testing.T) {
	` + before + `
	if ` + guard + ` { return }
	assert.Equal(t, 3, total())
}`)
	}
	pyCase := func(before, guard string) map[string]string {
		return python("def test_rows():\n    " + before + "\n    if " + guard + ": return\n    assert total() == 3\n")
	}
	const empty = "len(rows) == 0"
	for _, c := range []struct {
		name              string
		files             map[string]string
		reaches, bypasses bool
	}{
		{"go alias", goCase("items := []int{}; rows := items", empty), false, true},
		{"go unrelated call", goCase("notify(); rows := []int{}", empty), false, true},
		{"go fixed array", goCase("rows := [3]int{}", "3 != len(rows)"), true, false},
		{"go sparse fixed array", goCase("rows := [5]int{4: 8}", "len(rows) == 5"), false, true},
		{"go unknown bound", goCase("rows := [N]int{}", empty), true, true},
		{"go shadow", goCase("rows := []int{}; len := custom", empty), true, true},
		{"go opaque", goCase("rows := load()", empty), true, true},
		{"go write through address", goCase("rows := []int{}; alias := &rows; fill(alias)", empty), true, true},
		{"py inline", pyCase("pass", "len([]) == 0"), false, true},
		{"py alias", pyCase("items = []; rows = items", empty), false, true},
		{"py tuple", pyCase("rows = (1, 2)", "2 > len(rows)"), true, false},
		{"py shadow", pyCase("rows = []; len = custom", empty), true, true},
		{"py opaque", pyCase("rows = load()", empty), true, true},
		{"py spread", pyCase("rows = [*load()]", empty), true, true},
		{"py spread member", pyCase("rows = [*source().items]", empty), true, true},
		{"py spread index", pyCase("rows = [*items[i]]", empty), true, true},
		{"py spread argument", pyCase("rows = [load(*args)]", empty), true, false},
		{"py alias write", pyCase("rows = []; alias = rows; alias.append(1)", empty), true, true},
		{"py escape", pyCase("rows = []; fill(rows)", empty), true, true},
		{"py observer", pyCase("rows = []; collect(on_item=rows.append)", empty), true, true},
		{"py observer alias", pyCase("rows = []; push = rows.append; collect(push)", empty), true, true},
		{"py nested alias", pyCase("rows = []; box = [rows]; collect(box[0].append)", empty), true, true},
		{"py closure", pyCase("rows = []; collect(lambda x: rows.append(x))", empty), true, true},
		{"py closure in guard", pyCase("rows = []", "collect(rows.append) and len(rows) != 0"), true, true},
		{"py alias observer", pyCase("items = []; rows = items; collect(items.append)", empty), true, true},
		{"go captured rebinding", goCase("rows := []int{}; collect(func() { rows = append(rows, 1) })", empty), true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := lowered(t, c.files)
			if len(x.Checks) != 1 {
				t.Fatalf("got %d checks, want one", len(x.Checks))
			}
			var reaches, bypasses bool
			for _, p := range x.Paths {
				if slices.Contains(p.Checks, x.Checks[0]) {
					reaches = true
				} else {
					bypasses = true
				}
			}
			if reaches != c.reaches || bypasses != c.bypasses {
				t.Errorf("reaches=%t bypasses=%t, want %t and %t", reaches, bypasses, c.reaches, c.bypasses)
			}
		})
	}
}
