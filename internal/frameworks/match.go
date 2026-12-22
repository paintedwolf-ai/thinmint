package frameworks

import (
	"os"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Load reads the tables of a directory.
func Load(path string) (*Set, error) { return load(os.DirFS(path), ".") }

// Match is what the tables say of one identity.
type Match struct {
	Check     *CheckRow // either may be nil
	Lifecycle *LifecycleRow
	Unknown   []string // fields on which candidate rows differ
}

const unwritten = "the tables cannot be matched yet"

// Row returns the rows of a resolved name.
func (s *Set) Row(surface string, id resolve.Identity) (Match, bool) { panic(unwritten) }

// Link returns the rows of a name on the value that another row yields.
func (s *Set) Link(surface, chain, name string) (Match, bool) { panic(unwritten) }

// Matcher returns the rows of an operand in a group of matchers.
func (s *Set) Matcher(surface, group string, id resolve.Identity) (Match, bool) { panic(unwritten) }

// Registrations returns the rows that apply without a call, by an annotation, a
// base class or a convention.
func (s *Set) Registrations(surface string) []*LifecycleRow {
	var out []*LifecycleRow
	for _, t := range s.on(surface) {
		for _, name := range sortedNames(t.Lifecycle) {
			if r := t.Lifecycle[name]; slices.Contains([]string{"annotation", "base", "convention"}, r.By) {
				out = append(out, r)
			}
		}
	}
	return out
}

// Supplies reports whether a table lists the member for the module. The
// opposite is not known: no table says what a module lacks.
func (s *Set) Supplies(surface, module, member string) bool {
	return s.lists(surface, member, func(b Binding) bool { return b.Import == module })
}

// Ambient reports whether the runner supplies the name without an import.
func (s *Set) Ambient(surface, name string) bool {
	return s.lists(surface, name, func(b Binding) bool { return b.Ambient })
}

func (s *Set) lists(surface, name string, bound func(Binding) bool) bool {
	return slices.ContainsFunc(s.on(surface), func(t *Table) bool {
		return slices.ContainsFunc(t.Bind, bound) && (t.Checks[name] != nil || t.Lifecycle[name] != nil)
	})
}

func (s *Set) on(surface string) []*Table {
	return slices.DeleteFunc(slices.Clone(s.tables), func(t *Table) bool { return !slices.Contains(t.Surfaces, surface) })
}
