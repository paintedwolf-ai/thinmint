// Package language holds what differs between languages apart from how a
// construct is written. docs/frontend.md describes each rule.
package language

import (
	"embed"
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Surface is one language as the front end reads it.
type Surface struct {
	Name        string   `doc:"surface,required"`
	DisplayName string   `doc:"display,required"`
	Extensions  []string `doc:"extensions,required"`
	Rules       Rules    `doc:"rules,required"`
}

// Choice is one value of a rule.
type Choice string

const (
	None        Choice = "none"
	Block       Choice = "block"
	Function    Choice = "function"
	Declares    Choice = "declares"
	Assigns     Choice = "assigns"
	Shares      Choice = "shares"
	Reads       Choice = "reads"
	Copies      Choice = "copies"
	Listed      Choice = "listed"
	Functions   Choice = "functions"
	Types       Choice = "types"
	Bindings    Choice = "bindings"
	Imports     Choice = "imports"
	Bare        Choice = "bare"
	Qualified   Choice = "qualified"
	File        Choice = "file"
	Package     Choice = "package"
	Module      Choice = "module"
	Loaded      Choice = "loaded"
	Type        Choice = "type"
	Macro       Choice = "macro"
	Instance    Choice = "instance"
	Relative    Choice = "relative"
	Root        Choice = "root"
	Include     Choice = "include"
	Last        Choice = "last"
	First       Choice = "first"
	Path        Choice = "path"
	Members     Choice = "members"
	Error       Choice = "error"
	Overloads   Choice = "overloads"
	Yes         Choice = "yes"
	No          Choice = "no"
	Declared    Choice = "declared"
	Any         Choice = "any"
	Embedded    Choice = "embedded"
	Class       Choice = "class"
	Method      Choice = "method"
	Binds       Choice = "binds"
	Constant    Choice = "constant"
	Keyword     Choice = "keyword"
	Call        Choice = "call"
	Member      Choice = "member"
	Literal     Choice = "literal"
	Decl        Choice = "declaration"
	Value       Choice = "value"
	Identity    Choice = "identity"
	Primitive   Choice = "primitive"
	Coerces     Choice = "coerces"
	Record      Choice = "record"
	Collection  Choice = "collection"
	Left        Choice = "left"
	Unspecified Choice = "unspecified"
	Eager       Choice = "eager"
	Inline      Choice = "inline"
	Deferred    Choice = "deferred"
	Item        Choice = "item"
	Key         Choice = "key"
	Lambda      Choice = "lambda"
	Single      Choice = "single"
	Body        Choice = "body"
	Throw       Choice = "throw"
	Abort       Choice = "abort"
)

// Rules has one field for each language rule. Every surface states them all.
type Rules struct {
	ScopeRules
	ImportRules
	NameRules
	ValueRules
	RunRules
}

// ScopeRules say where a name is visible.
type ScopeRules struct {
	ScopeLocals     Choice   `doc:"scope.locals,required" oneof:"block function"`
	ScopeAssignment Choice   `doc:"scope.assignment,required" oneof:"declares assigns"`
	ScopeClosure    Choice   `doc:"scope.closure,required" oneof:"shares reads copies listed"`
	ScopeNested     Choice   `doc:"scope.nested,required" oneof:"shares reads none"`
	ScopeHoists     []Choice `doc:"scope.hoists,required" oneof:"functions types bindings imports"`
	ScopeMembers    Choice   `doc:"scope.members,required" oneof:"bare qualified"`
	ScopeFiles      Choice   `doc:"scope.files,required" oneof:"file package module loaded"`
	ScopeSpaces     []Choice `doc:"scope.spaces,required" oneof:"function type macro instance"`
	ScopeImplicit   []string `doc:"scope.implicit,required"`                           // the names a lambda without parameters supplies
	ScopeRedeclares Choice   `doc:"scope.redeclares,required" oneof:"reuses new none"` // a second declaration of a name in one scope
}

// ImportRules say what an import finds and binds.
type ImportRules struct {
	ImportPath     ImportPath     `doc:"import.path,required"`
	ImportBinds    Choice         `doc:"import.binds,required" oneof:"last first path members none"`
	ImportConflict ImportConflict `doc:"import.conflict,required"`
	ImportImplicit Implicit       `doc:"import.implicit,required"`
}

// NameRules say what a name or a member refers to.
type NameRules struct {
	MemberSelf     Self     `doc:"member.self,required"`
	MemberOpen     Choice   `doc:"member.open,required" oneof:"yes no"`
	MemberDynamic  []string `doc:"member.dynamic,required"`
	MemberAccessor Choice   `doc:"member.accessor,required" oneof:"none declared any"`
	MemberPromotes Choice   `doc:"member.promotes,required" oneof:"none embedded"`
	NameCalls      Choice   `doc:"name.calls,required" oneof:"yes no"`
	NameCase       []Choice `doc:"name.case,required" oneof:"function class method"` // the spaces that ignore case
	NameSuffix     string   `doc:"name.suffix,required"`                             // empty when annotations have none
	ElementHost    Choice   `doc:"element.host,required" oneof:"lower none"`         // which element names never refer to a local
	PatternName    Choice   `doc:"pattern.name,required" oneof:"binds constant"`
}

// ValueRules say what values are and how they compare.
type ValueRules struct {
	Construct    Construct           `doc:"construct.by,required"`
	ValueFalsy   []string            `doc:"value.falsy,required" oneof:"null zero nan empty_text zero_text empty_collection"`
	ValueEq      Choice              `doc:"value.eq,required" oneof:"value identity primitive coerces"`
	ValueCopies  []Choice            `doc:"value.copies,required" oneof:"record collection"`
	ValueTypes   map[string][]string `doc:"value.types,required" oneof:"text bytes integer float number bool list map set tuple null"` // what the values of a built-in type are
	OperatorUser []string            `doc:"operator.user,required"`                                                                    // operators of the tree, and truth, text and iterate
}

// RunRules say what runs and how it ends.
type RunRules struct {
	CallOrder         Choice          `doc:"call.order,required" oneof:"left unspecified"`
	CallAsync         Choice          `doc:"call.async,required" oneof:"eager inline deferred none"`
	LoopSingle        Choice          `doc:"loop.single,required" oneof:"item key"`
	BindingSuccess    []string        `doc:"binding.success,required" oneof:"index conversion receive"`
	ReturnLast        Choice          `doc:"return.last,required" oneof:"none lambda single body"`
	FailureTypes      FailureTypes    `doc:"failure.types,required"`
	FailureOperations []string        `doc:"failure.operations,required" oneof:"null_member member index key divide convert present overflow iterate unpack unbound match"`
	FailureEffect     Choice          `doc:"failure.effect,required" oneof:"throw abort"`
	BuildNames        map[string]bool `doc:"build.names,required"`
}

// ImportPath says how an import path names a file.
type ImportPath struct {
	By       Choice   `doc:"by,required" oneof:"relative package root include module"`
	Suffixes []string `doc:"suffixes"` // tried in order after the path
}

// ImportConflict says what two wildcards that supply one name mean.
type ImportConflict struct {
	Value    Choice `doc:"value,required" oneof:"error overloads last"`
	Function Choice `doc:"function,required" oneof:"error overloads last"`
	Type     Choice `doc:"type,required" oneof:"error overloads last"`
	Macro    Choice `doc:"macro,required" oneof:"error overloads last"`
}

// Implicit is what a file sees without writing an import.
type Implicit struct {
	Modules []string `doc:"modules"`
	Ambient []string `doc:"ambient"`
}

// Self names the current object and its base.
type Self struct {
	Names          []string `doc:"names"`
	Base           []string `doc:"base"`
	FirstParameter bool     `doc:"first_parameter"`
}

// Construct says how an instance is made.
type Construct struct {
	By          []Choice `doc:"by,required" oneof:"keyword call member literal declaration"`
	Member      string   `doc:"member"`      // the member that makes one, such as new
	Constructor string   `doc:"constructor"` // the declaration that runs, such as initialize
}

// FailureTypes is the tree of failure types a handler can name.
type FailureTypes struct {
	Root      string            `doc:"root,required"`
	Assertion string            `doc:"assertion"` // empty when a failed assertion has no type
	Parents   map[string]string `doc:"parents"`
}

//go:embed *.yaml
var files embed.FS

var surfaces = func() []*Surface {
	entries, err := files.ReadDir(".")
	if err != nil {
		panic(err)
	}
	var out []*Surface
	for _, e := range entries {
		data, err := files.ReadFile(e.Name())
		if err != nil {
			panic(err)
		}
		s, err := Decode(docload.Source{Name: "language/" + e.Name(), Data: data})
		if err != nil {
			panic(err)
		}
		if s.Name+".yaml" != e.Name() {
			panic("language/" + e.Name() + ": the file is not named after the surface " + s.Name)
		}
		out = append(out, s)
	}
	return out
}()

// Decode reads one surface file.
func Decode(src docload.Source) (*Surface, error) {
	n, err := docload.Decode(src)
	if err != nil {
		return nil, err
	}
	s := &Surface{}
	if err := docload.Into(n, s); err != nil {
		return nil, err
	}
	types := s.Rules.FailureTypes
	for child, parent := range types.Parents {
		if _, ok := types.Parents[parent]; !ok && parent != types.Root {
			return nil, n.Object["rules"].Object["failure.types"].Errorf("%s is below %s, which is not in the tree", child, parent)
		}
	}
	return s, nil
}

// Surfaces returns every surface in the order of their names.
func Surfaces() []*Surface { return surfaces }

// ForPath returns the surface that reads a file with this name.
func ForPath(name string) (*Surface, bool) {
	ext := strings.ToLower(path.Ext(name))
	for _, s := range surfaces {
		for _, x := range s.Extensions {
			if x == ext {
				return s, true
			}
		}
	}
	return nil, false
}
