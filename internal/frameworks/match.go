package frameworks

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Load reads the tables of a directory with checks/ and lifecycle/, and no others.
func Load(path string) (*Set, error) { return load(os.DirFS(path), ".") }

// Match is what the tables say of one name. More than one table can.
type Match struct {
	From      []Origin
	checks    [][]*CheckRow // the alternatives of each origin
	lifecycle [][]*LifecycleRow
}

// Origin is the table and the name that a row stands under.
type Origin struct {
	Framework, Name string
	Bind            []Binding
}

// Check returns the check row for a call, and the fields that are not known. It
// is nil if there is none that fits.
func (m Match) Check(c Call) (*CheckRow, []string) { return choose[CheckRow](m.checks, c) }

// Optional lists the places where an alternative asks for no argument. A null
// there is none.
func (m Match) Optional() []int {
	var out []int
	for _, rows := range m.checks {
		for _, r := range rows {
			if r.Takes == nil {
				continue
			}
			for i, t := range r.Takes.Types {
				if t == NoArgument && !slices.Contains(out, i) {
					out = append(out, i)
				}
			}
		}
	}
	return out
}

// Assigned reports whether the check rows are about an assignment to the name.
func (m Match) Assigned() bool {
	return slices.ContainsFunc(m.checks, func(rows []*CheckRow) bool { return slices.ContainsFunc(rows, (*CheckRow).Assigned) })
}

// Lifecycle returns the lifecycle row for a call, and the fields that are not
// known. It is nil if there is none.
func (m Match) Lifecycle(c Call) (*LifecycleRow, []string) {
	return choose[LifecycleRow](m.lifecycle, c)
}

// ParameterHooks reports whether every candidate is a hook with at most
// parameter inputs. An option can change what a row provides.
func (m Match) ParameterHooks() bool {
	suitable := func(r *LifecycleRow) bool {
		return r.Registers == "hook" && (r.Through == "" || r.Through == "parameter")
	}
	for _, rows := range m.lifecycle {
		for _, r := range rows {
			if !suitable(r) || slices.ContainsFunc(r.Options, func(o Option[LifecycleRow]) bool { return !suitable(o.row) }) {
				return false
			}
		}
	}
	return true
}

// Chosen lists the places whose value the options of a lifecycle row explain:
// one that chooses an option or may, and one that switches it off. It is true if
// an option holds or may hold.
func (m Match) Chosen(c Call) (places []Source, any bool) {
	for _, rows := range m.lifecycle {
		for _, r := range rows {
			for _, o := range r.Options {
				holds := o.holds(c) != no
				if holds || o.Not != nil {
					places = append(places, o.At...)
				}
				any = any || holds
			}
		}
	}
	return places, any
}

// Row returns the rows of a resolved name. The members of a provided value have
// the name of that value as their module. runners are the frameworks that may run
// the code, or none if that is not known. Only their ambient names count.
func (s *Set) Row(surface string, id resolve.Identity, runners ...string) (Match, bool) {
	return s.match(surface, lastPart(strings.Join(id.Members, ".")), func(t *Table, name string) bool {
		return t.group() == "" && t.reaches(surface, id, name, runners)
	})
}

// Instance returns the rows of the name that makes a value which the lifecycle
// provides, as unittest.mock.MagicMock does. The value is what a call of it gives.
func (s *Set) Instance(surface, provided string) (Match, bool) {
	at := strings.LastIndex(provided, separator(surface))
	if at < 0 {
		return Match{}, false
	}
	module, made := provided[:at], provided[at+len(separator(surface)):]
	return s.match(surface, made, func(t *Table, name string) bool {
		return t.group() == "" && name == made && slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Import == module })
	})
}

// Matcher returns the rows of an operand in a group of matchers.
func (s *Set) Matcher(surface, group string, id resolve.Identity, runners ...string) (Match, bool) {
	return s.match(surface, lastPart(strings.Join(id.Members, ".")), func(t *Table, name string) bool {
		return t.group() == group && t.reaches(surface, id, name, runners)
	})
}

// AnyMatcher returns the rows of a value in whatever groups of matchers have it.
func (s *Set) AnyMatcher(surface string, id resolve.Identity, runners ...string) (Match, bool) {
	return s.match(surface, lastPart(strings.Join(id.Members, ".")), func(t *Table, name string) bool {
		return t.group() != "" && t.reaches(surface, id, name, runners)
	})
}

// Equal returns the rows of a matcher that takes part in the equality of the
// language, with its group.
func (s *Set) Equal(surface string, id resolve.Identity, runners ...string) (m Match, group string, ok bool) {
	m, ok = s.match(surface, lastPart(strings.Join(id.Members, ".")), func(t *Table, name string) bool {
		if !slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Equality }) || !t.reaches(surface, id, name, runners) {
			return false
		}
		group = t.group()
		return true
	})
	return m, group, ok
}

// Near reports whether a name comes from where the matchers of a group do, so
// that what it gives can be one that no table lists.
func (s *Set) Near(surface, group string, id resolve.Identity) bool {
	return slices.ContainsFunc(s.on(surface), func(t *Table) bool {
		return t.accepts(id) && t.group() == group && slices.ContainsFunc(t.Bind, func(b Binding) bool {
			_, inside := id.In(b.Import)
			return b.Import != "" && (inside || id.Outcome == resolve.External && id.Module != "" && strings.HasPrefix(b.Import, id.Module+separator(surface)))
		})
	})
}

// Handle reports whether a value that the lifecycle provides under this name is
// one through which a test fails.
func (s *Set) Handle(surface, provided string) bool {
	return slices.ContainsFunc(s.on(surface), func(t *Table) bool {
		if !slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Provided == provided && provided != "" }) {
			return false
		}
		for _, rows := range t.Checks {
			if slices.ContainsFunc(rows, func(r *CheckRow) bool { return r.Effect == "failure" }) {
				return true
			}
		}
		return false
	})
}

// Receiver returns what the block of a call runs on, for a call with this many
// arguments beside the block. It is false if no row says anything of it. If the
// rows that can apply disagree, there may be a receiver and it is empty, so
// nothing is known of a bare name in the block.
func (s *Set) Receiver(surface string, id resolve.Identity, arguments int, runners ...string) (Receiver, bool) {
	m, _ := s.Row(surface, id, runners...)
	said := append(receivers[CheckRow](m.checks, arguments), receivers[LifecycleRow](m.lifecycle, arguments)...)
	switch said = slices.Compact(said); {
	case len(said) > 1:
		return Receiver{}, true
	case len(said) == 0:
		return Receiver{}, false
	}
	return said[0], said[0] != Receiver{}
}

// receivers returns what each row that takes this many arguments says.
func receivers[R any, P rowType[R]](origins [][]*R, arguments int) []Receiver {
	var out []Receiver
	for _, rows := range origins {
		for _, r := range rows {
			if t := P(r).takes(); t == nil || t.Count == nil || arguments < 0 || slices.Contains(t.Count, arguments) {
				out = append(out, P(r).receiver())
			}
		}
	}
	return out
}

// Bases returns the direct bases of a failure type, or of the type of a receiver,
// that a table describes. It is false if none does, and then nothing is known of
// them.
func (s *Set) Bases(surface, name string) ([]string, bool) {
	for _, t := range s.on(surface) {
		if bases, ok := t.Derives[name]; ok {
			return bases, true
		}
	}
	return nil, false
}

// Link returns the rows of a name on the value that another row yields. The
// name () is for calling that value.
func (s *Set) Link(surface, chain, name string) (Match, bool) {
	return s.match(surface, lastPart(name), func(t *Table, row string) bool {
		return row == name && slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Chain == chain && chain != "" })
	})
}

// Registrations returns the rows that apply without a call: by an annotation, a
// base class or a convention, and values that a runner supplies by name.
func (s *Set) Registrations(surface string) []Match {
	var out []Match
	for _, t := range s.on(surface) {
		for _, name := range sortedNames(t.Lifecycle) {
			for _, r := range t.Lifecycle[name] {
				if slices.Contains([]string{"annotation", "base", "convention"}, r.By) || r.Registers == "provider" && r.By == "" {
					out = append(out, Match{From: []Origin{t.origin(name)}, lifecycle: [][]*LifecycleRow{{r}}})
				}
			}
		}
	}
	return out
}

// Supplies reports whether a table lists the member for a module, a base class or
// a provided type, and whether that is a macro. If none does, nothing is known: no table
// says what a module lacks.
func (s *Set) Supplies(surface, module, member string) (found, macro bool) {
	m, found := s.match(surface, lastPart(member), func(t *Table, name string) bool {
		return name == member && slices.ContainsFunc(t.Bind, func(b Binding) bool {
			return module != "" && (b.Import == module || b.Base == module || b.Provided == module)
		})
	})
	return found, slices.ContainsFunc(m.From, func(o Origin) bool {
		return slices.ContainsFunc(o.Bind, func(b Binding) bool { return b.Import == module && b.Space == "macro" })
	})
}

// Extends reports whether a table lists the member among those that an import of
// the module adds to values of other types. Such a member is no name of the
// module, so Supplies does not list it.
func (s *Set) Extends(surface, module, member string) bool {
	_, ok := s.match(surface, lastPart(member), func(t *Table, name string) bool {
		return name == member && slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Extension == module && module != "" })
	})
	return ok
}

// Ambient reports whether the runner supplies the name without an import.
func (s *Set) Ambient(surface, name string) bool {
	_, ok := s.match(surface, lastPart(name), func(t *Table, row string) bool {
		return row == name && slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Ambient })
	})
	return ok
}

// Result is the full name of the type that a call of something outside the tree
// gives. It is false if no row states one, or if the rows of a name do not agree.
func (s *Set) Result(surface string, callee resolve.Identity) (name string, ok bool) {
	m, _ := s.Row(surface, callee)
	for _, rows := range m.checks {
		for _, r := range rows {
			if r.ResultType == "" || ok && r.ResultType != name {
				return "", false
			}
			name, ok = r.ResultType, true
		}
	}
	return name, ok
}

// unbound lists the types of results whose members no table describes.
func (s *Set) unbound() []error {
	var errs []error
	for _, t := range s.tables {
		for _, name := range sortedNames(t.Checks) {
			for _, r := range t.Checks[name] {
				for _, surface := range t.Surfaces {
					if r.ResultType != "" && !slices.ContainsFunc(s.on(surface), func(o *Table) bool {
						return slices.ContainsFunc(o.Bind, func(b Binding) bool { return b.Provided == r.ResultType })
					}) {
						errs = append(errs, fmt.Errorf("%s: %s: no table on %s is about a provided %s", t.Name, name, surface, r.ResultType))
					}
				}
			}
		}
	}
	return errs
}

func lastPart(name string) string { return name[strings.LastIndex(name, ".")+1:] }

// place is a name in a table.
type place struct {
	table *Table
	name  string
}

// index sorts the names of every table by surface and by their last part.
func (s *Set) index() {
	s.places = map[string]map[string][]place{}
	for _, t := range s.tables {
		names := slices.Sorted(slices.Values(append(sortedNames(t.Checks), sortedNames(t.Lifecycle)...)))
		for _, surface := range t.Surfaces {
			if s.places[surface] == nil {
				s.places[surface] = map[string][]place{}
			}
			for _, name := range names {
				last := lastPart(name)
				s.places[surface][last] = append(s.places[surface][last], place{t, name})
				if slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Callable == name }) {
					s.places[surface][""] = append(s.places[surface][""], place{t, name})
				}
			}
		}
	}
}

// match returns the rows whose last part is last and that found accepts.
func (s *Set) match(surface, last string, found func(t *Table, name string) bool) (Match, bool) {
	var m Match
	for _, p := range s.places[surface][last] {
		t, name := p.table, p.name
		if !found(t, name) {
			continue
		}
		// A convention is about declarations. No use of a name reaches it.
		called := slices.DeleteFunc(slices.Clone(t.Lifecycle[name]), func(r *LifecycleRow) bool { return r.By == "convention" })
		if len(t.Checks[name])+len(called) == 0 {
			continue
		}
		m.From = append(m.From, t.origin(name))
		m.checks = append(m.checks, t.Checks[name])
		m.lifecycle = append(m.lifecycle, called)
	}
	return m, m.From != nil
}

func (s *Set) on(surface string) []*Table {
	return slices.DeleteFunc(slices.Clone(s.tables), func(t *Table) bool { return !slices.Contains(t.Surfaces, surface) })
}

func (t *Table) origin(name string) Origin { return Origin{t.Framework, name, t.Bind} }

// group returns the group of matchers that a table holds, if it holds one. Its
// rows mean something only as an operand.
func (t *Table) group() string {
	for _, b := range t.Bind {
		if b.Matcher != "" {
			return b.Matcher
		}
	}
	return ""
}

// Only a table supplied by the caller may define the meaning of project code.
func (t *Table) accepts(id resolve.Identity) bool {
	return len(id.Writes) == 0 && (id.Outcome == resolve.External || !t.bundled && id.Outcome == resolve.Definite)
}

// reaches reports whether a binding of the table leads to its row name from id.
// An import may state the first parts of that name as its module.
func (t *Table) reaches(surface string, id resolve.Identity, name string, runners []string) bool {
	if !t.accepts(id) {
		return false
	}
	parts := strings.Split(name, ".")
	return slices.ContainsFunc(t.Bind, func(b Binding) bool {
		if id.LoadedValue() {
			return b.Import == id.Module && b.Callable == name
		}
		if b.Ambient {
			if b.From != nil && len(runners) > 0 && !slices.ContainsFunc(runners, func(r string) bool { return slices.Contains(b.From, r) }) {
				return false
			}
			return id.Outcome == resolve.External && id.Module == "" && strings.Join(id.Members, ".") == name
		}
		at := b.Import + b.Extension + b.Base + b.Provided // one of them is set
		for i := range parts {
			module := strings.Join(append([]string{at}, parts[:i]...), separator(surface))
			if members, ok := id.In(module); at != "" && ok && slices.Equal(members, parts[i:]) {
				return true
			}
		}
		return false
	})
}

// separator is what the surface writes between the parts of a full name.
func separator(surface string) string {
	for _, s := range language.Surfaces() {
		if s.Name == surface {
			return s.Rules.NamePath.Separator
		}
	}
	return "."
}
