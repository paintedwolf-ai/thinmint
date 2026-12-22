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
type Identity struct {
	Outcome    Outcome
	Decl       syntax.Node // Definite
	Module     string      // External; empty for a name that needs no import
	Members    []string    // External
	Binding    Binding
	Reason     string        // Unknown
	Candidates []syntax.Node // Unknown
	Assumed    []Assumption

	style style
	space *space // the package or namespace that Decl is a part of
	dir   string // a directory that is a package without a file of its own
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

// Assumption is what an identity relies on without evidence in the source.
type Assumption struct {
	Reason, Name string
	At           syntax.Node
}

// style is how a surface writes a full name.
type style struct {
	root, separator string
	apart           bool // the path of a module is no part of the names in it
}

func (s style) join(parts ...string) string {
	sep := s.separator
	if sep == "" {
		sep = "."
	}
	return strings.Join(parts, sep)
}

// FullName is the name of an External identity as rule files write it, such as
// java.lang.Error. It is empty for any other identity.
func (id Identity) FullName() string {
	if id.Outcome != External {
		return ""
	}
	if id.Module == "" || id.style.apart {
		return id.style.root + id.style.join(id.Members...)
	}
	return id.style.join(append([]string{id.Module}, id.Members...)...)
}

// In gives the names that lead from a module or type to an External identity.
// It is false if the identity is not inside it. An import can stop at any part
// of a path, so unittest with mock, patch is in unittest.mock as patch. The name
// of the module can be written in full, with the root of the surface in front.
func (id Identity) In(module string) ([]string, bool) {
	if id.Outcome != External {
		return nil, false
	}
	at := id.Module
	if id.style.apart && at != "" {
		if at == module {
			return id.Members, true
		}
		at = ""
	}
	module = strings.TrimPrefix(module, id.style.root)
	for i := 0; ; i++ {
		if at == module {
			return id.Members[i:], true
		}
		if i == len(id.Members) {
			return nil, false
		}
		if at == "" {
			at = id.Members[i]
		} else {
			at = id.style.join(at, id.Members[i])
		}
	}
}
