package resolve

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Outcome says how far an identity is known.
type Outcome uint8

const (
	Unknown Outcome = iota
	Definite
	External
)

// Identity is what a name, member, type or callee refers to.
//
// Decl is the function, class, field or parameter that declares it. For any
// other variable it is the name, pattern or member that first gives it a value,
// and for a module it is the root of a file of the module.
//
// The Binding is set whenever the variable that was read is known, also if what
// the variable holds is not. A name that only refers to another declaration,
// such as an import or an alias, has the outcome of that declaration and the
// Binding of the name itself.
//
// Module and Members are the full name. An External identity always has one. A
// Definite one has it if the source or a manifest states where the declaration
// belongs, so an explicit table can describe a library in the tree.
type Identity struct {
	Outcome    Outcome
	Decl       syntax.Node // Definite
	Module     string      // the module of the full name; empty for a name that needs no import
	Members    []string    // the names that lead on from the module
	Binding    Binding
	Reason     string        // Unknown
	Candidates []syntax.Node // Unknown
	Assumed    []Assumption
	Writes     []syntax.Node // members, as in m.now = f, that give the same name another value
	Placed     []Assumption  // Definite: what the full name relies on, and nothing else does

	from  origin
	flags identityFlags

	also  []route // Definite: other names that lead to Decl
	style style
	space *space // the package or namespace that Decl is a part of
	dir   string // a directory that is a package without a file of its own
}

type identityFlags uint16

const (
	flagItself      identityFlags = 1 << iota // a class as it is, and not an object of it
	flagCertain                               // the file has the name whatever part of its code ran
	flagIndirect                              // reaching this declaration through a pointer alias
	flagSilent                                // neither the file nor a file whose names it takes writes the name
	flagGetters                               // alternatives are all known descriptors
	flagLoaded                                // the value returned by a module loader
	flagTypeOnly                              // a type without an established runtime value
	flagProvided                              // a supplied value may inherit shared members
	flagAmbientNull                           // an alias keeps the value of the ambient binding
	flagReceiver                              // a type names members without naming their storage
	flagFieldKey                              // a bare key names a field or could do so
)

// An external member reached through a receiver can have the same qualified
// name as one on the module without sharing its storage.
func (id Identity) onReceiver() bool { return id.flags&flagReceiver != 0 }

// Provided names a value supplied to a test by its framework.
func Provided(name string) *Identity {
	return &Identity{Outcome: External, Module: name, flags: flagProvided}
}

// Supplied reports whether the lifecycle supplied the receiver.
func (id Identity) Supplied() bool { return id.flags&flagProvided != 0 }

// LoadedValue distinguishes the value returned by a loader from a namespace.
func (id Identity) LoadedValue() bool {
	return id.Outcome == External && len(id.Members) == 0 && id.flags&flagLoaded != 0
}

// OnlyGetters reports whether a disputed name can only refer to descriptors
// listed by the language.
func (id Identity) OnlyGetters() bool {
	return id.Outcome == Unknown && id.flags&flagGetters != 0 && len(id.Writes) == 0
}

func itselfFlag(on bool) identityFlags {
	if on {
		return flagItself
	}
	return 0
}

// Binding is one variable. It is comparable, and the same for every read and
// write of the variable.
//
// Scope is the node that owns the name: the block, function, lambda, loop, arm
// or file that declares it, the class of a member, or the collection of an
// entry. If a second declaration in the same scope is another variable, as in
// let x = 1; let x = 2;, Scope is the declaration itself. Module is set in place
// of Scope for a name outside the tree.
type Binding struct {
	Scope        syntax.Node
	Module, Name string
}

// style is how a surface writes a full name.
type style struct {
	separator string
}

func (s style) separates(r rune) bool {
	return strings.ContainsRune(s.separator, r)
}

func (s style) lastComponent(name string) string {
	var last string
	for part := range strings.FieldsFuncSeq(name, s.separates) {
		last = part
	}
	return last
}

func (s style) join(parts ...string) string {
	sep := s.separator
	if sep == "" {
		sep = "."
	}
	return strings.Join(parts, sep)
}

// write gives a full name as rule files write it, such as unittest.TestCase.
func (s style) write(r route) string {
	if r.module == "" {
		if len(r.members) == 0 {
			return ""
		}
		return s.join(r.members...)
	}
	return s.join(append([]string{r.module}, r.members...)...)
}

// FullName is the full name of an identity, or empty if it has none.
func (id Identity) FullName() string { return id.style.write(route{id.Module, id.Members}) }

// In gives the names that lead from a module or type to an identity. It is false
// if the identity is not inside it. An import can stop at any part of a path, so
// unittest with mock, patch is in unittest.mock as patch. The name of the module
// can be written in full, with the root of the surface in front. A declaration
// is also in each package through which it was reached.
func (id Identity) In(module string) ([]string, bool) {
	for _, r := range id.routes() {
		if names, ok := id.style.in(r, module); ok {
			return names, true
		}
	}
	return nil, false
}

func (s style) in(r route, module string) ([]string, bool) {
	at := r.module
	for i := 0; ; i++ {
		if at == module {
			return r.members[i:], true
		}
		if i == len(r.members) {
			return nil, false
		}
		if at == "" {
			at = r.members[i]
		} else {
			at = s.join(at, r.members[i])
		}
	}
}
