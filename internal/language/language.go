// Package language holds what differs between languages apart from how a
// construct is written. docs/frontend.md describes each rule.
package language

import (
	"embed"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Surface is one language as the front end reads it.
type Surface struct {
	Name        string   `doc:"surface,required"`
	DisplayName string   `doc:"display,required"`
	Extensions  []string `doc:"extensions,required"`
	Unresolved  string   `doc:"unresolved"` // why the resolver answers unknown for every name, until it reads them
	Rules       Rules    `doc:"rules,required"`
}

// Choice is one value of a rule.
type Choice string

const (
	None       Choice = "none"
	Block      Choice = "block"
	Function   Choice = "function"
	Declares   Choice = "declares"
	Assigns    Choice = "assigns"
	Shares     Choice = "shares"
	Reads      Choice = "reads"
	Copies     Choice = "copies"
	Listed     Choice = "listed"
	Functions  Choice = "functions"
	Types      Choice = "types"
	Bindings   Choice = "bindings"
	Constants  Choice = "constants"
	Imports    Choice = "imports"
	Bare       Choice = "bare"
	Qualified  Choice = "qualified"
	File       Choice = "file"
	Package    Choice = "package"
	Module     Choice = "module"
	Loaded     Choice = "loaded"
	Type       Choice = "type"
	Macro      Choice = "macro"
	Instance   Choice = "instance"
	Relative   Choice = "relative"
	Root       Choice = "root"
	Include    Choice = "include"
	Directory  Choice = "directory"
	Last       Choice = "last"
	First      Choice = "first"
	Path       Choice = "path"
	Members    Choice = "members"
	Error      Choice = "error"
	Overloads  Choice = "overloads"
	Yes        Choice = "yes"
	No         Choice = "no"
	Declared   Choice = "declared"
	Any        Choice = "any"
	Embedded   Choice = "embedded"
	Lower      Choice = "lower"
	Class      Choice = "class"
	Method     Choice = "method"
	Binds      Choice = "binds"
	Constant   Choice = "constant"
	Keyword    Choice = "keyword"
	Call       Choice = "call"
	Member     Choice = "member"
	Literal    Choice = "literal"
	Decl       Choice = "declaration"
	Value      Choice = "value"
	Identity   Choice = "identity"
	Record     Choice = "record"
	Collection Choice = "collection"
	Eager      Choice = "eager"
	Inline     Choice = "inline"
	Deferred   Choice = "deferred"
	New        Choice = "new"
	Reuses     Choice = "reuses"
	Item       Choice = "item"
	Key        Choice = "key"
	Lambda     Choice = "lambda"
	Single     Choice = "single"
	Body       Choice = "body"
	Around     Choice = "around"
	Throw      Choice = "throw"
	Shared     Choice = "shared"
	Apart      Choice = "apart"
	After      Choice = "after"
	Before     Choice = "before"
	Reader     Choice = "reader"
	Writer     Choice = "writer"
	Accessor   Choice = "accessor"
	Alias      Choice = "alias"
	Removes    Choice = "removes"
	Hides      Choice = "hides"
	Both       Choice = "both"
	Refines    Choice = "refines"
	Uses       Choice = "uses"
	Keeps      Choice = "keeps"
	Abort      Choice = "abort"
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
	ScopeHoists     Hoists   `doc:"scope.hoists,required"`
	ScopeMembers    Choice   `doc:"scope.members,required" oneof:"bare qualified"`
	ScopeFiles      Choice   `doc:"scope.files,required" oneof:"file package module loaded"`
	ScopeSpaces     []Choice `doc:"scope.spaces,required" oneof:"function method type macro instance"`
	ScopeImplicit   []string `doc:"scope.implicit,required"`                           // the names a lambda without parameters supplies
	ScopeDefaults   Choice   `doc:"scope.defaults,required" oneof:"around inside"`     // where the default and the type of a parameter are read
	ScopeReceiver   Choice   `doc:"scope.receiver,required" oneof:"declares refers"`   // what a type argument of a receiver does
	ScopeRedeclares Choice   `doc:"scope.redeclares,required" oneof:"reuses new none"` // a second declaration of a name in one scope

	ScopeTypes Choice `doc:"scope.types,required" oneof:"declaration value"` // what gives a variable that states no type its type

	ScopeTable Table `doc:"scope.table,required"`
}

// Table lists the functions through which a file can get names that no source
// states. Each is written without the table of another place.
type Table struct {
	File   []string `doc:"file"`   // give the names of the file as a table, such as globals()
	Around []string `doc:"around"` // give those of the module or class around the call, such as locals()
	Runs   []string `doc:"runs"`   // run a text as code there, such as exec(text)
}

// Hoists lists, for each place, the declarations that are visible before the
// point where they stand. A module here is a file or a namespace.
type Hoists struct {
	Module   []Choice `doc:"module" oneof:"functions types bindings constants imports"`
	Class    []Choice `doc:"class" oneof:"functions types bindings constants imports"`
	Function []Choice `doc:"function" oneof:"functions types bindings constants imports"` // what a function owns apart from its blocks
	Block    []Choice `doc:"block" oneof:"functions types bindings constants imports"`
	Owns     []Choice `doc:"owns" oneof:"functions types bindings constants imports"`  // hide what is further out before they have a value
	Itself   bool     `doc:"itself"`                                                   // a local is visible in its own value
	Later    []Choice `doc:"later" oneof:"functions types bindings constants imports"` // visible only to a function inside, which runs later
}

// ImportRules say what an import finds and binds.
type ImportRules struct {
	ImportPath     ImportPath     `doc:"import.path,required"`
	ImportBinds    Choice         `doc:"import.binds,required" oneof:"last first path members none"`
	ImportConflict ImportConflict `doc:"import.conflict,required"`
	ImportImplicit Implicit       `doc:"import.implicit,required"`

	ImportCalls   map[string]Choice `doc:"import.calls,required" oneof:"relative root"` // functions that load a file, and how each reads its path
	ImportAnchors Anchors           `doc:"import.anchors,required"`
	ImportExports Exports           `doc:"import.exports,required"`

	ImportFallback []Choice `doc:"import.fallback,required" oneof:"function constant"` // the spaces whose names can also come from the root
}

// NameRules say what a name or a member refers to.
type NameRules struct {
	MemberSelf       Self     `doc:"member.self,required"`
	MemberOpen       Choice   `doc:"member.open,required" oneof:"yes no"`
	MemberDynamic    []string `doc:"member.dynamic,required"`
	MemberWriteHooks []string `doc:"member.write_hooks"`
	MemberSetters    []string `doc:"member.setters,required"`
	MemberNames      Names    `doc:"member.names,required"`
	MemberEnter      string   `doc:"member.enter,required"`   // the member whose result a resource binds, if it is not the resource itself
	MemberExit       string   `doc:"member.exit,required"`    // the member that closes a resource and may keep a failure from leaving its block
	MemberPrivate    string   `doc:"member.private,required"` // what a name starts with that only its own class can use
	MemberAccessor   Choice   `doc:"member.accessor,required" oneof:"none declared any"`
	MemberPromotes   Choice   `doc:"member.promotes,required" oneof:"none embedded"`
	MemberKeys       Choice   `doc:"member.keys,required" oneof:"yes no"` // whether the text keys of a map name its members
	MemberStatic     Choice   `doc:"member.static,required" oneof:"shared apart"`
	// MemberCalls has the functions that change the members of the class around the call.
	MemberCalls   map[string]Choice `doc:"member.calls,required" oneof:"after before class reader writer accessor alias removes hides both refines uses keeps"`
	MemberRebinds []string          `doc:"member.rebinds,required"` // functions that run a block on another object

	NamePath     NamePath `doc:"name.path,required"`
	NameCalls    Choice   `doc:"name.calls,required" oneof:"yes no"`
	NameCase     []Choice `doc:"name.case,required" oneof:"function class method"` // the spaces that ignore case
	NameReplaces Choice   `doc:"name.replaces,required" oneof:"yes no"`            // whether an annotation can put something else in place of what it marks
	NameAssigned Choice   `doc:"name.assigned,required" oneof:"yes no"`            // whether an assignment to the name of a declared function or type can put something else in its place
	NameSuffix   string   `doc:"name.suffix,required"`                             // empty when annotations have none
	ElementHost  Choice   `doc:"element.host,required" oneof:"lower none"`         // which element names never refer to a local
	PatternName  Choice   `doc:"pattern.name,required" oneof:"binds constant"`
}

// ValueRules say what values are and how they compare.
type ValueRules struct {
	Construct      Construct `doc:"construct.by,required"`
	ValueFalsy     []string  `doc:"value.falsy,required" oneof:"null zero nan empty_text zero_text empty_collection"`
	ValueCopies    []Choice  `doc:"value.copies,required" oneof:"record collection"`
	ValueEmptyNull []string  `doc:"value.empty_null,required" oneof:"slice map"`
	// ValueTypes lists what the values of a built-in type are. A type belongs here
	// only if a call of it gives such a value or cannot succeed. Date() in JavaScript
	// gives a text and no date.
	ValueTypes map[string][]string `doc:"value.types,required" oneof:"text bytes integer float number bool list map set tuple object null"`
	// OperatorUser has the operators of the tree, and words for what no operator writes.
	OperatorUser []string `doc:"operator.user,required" oneof:"eq ne same not_same loose_eq loose_ne lt le gt ge compare in not_in has_key matches not_matches and or coalesce not add sub mul div floor_div mod pow pos matmul ushr neg bit_and bit_or bit_xor bit_not bit_clear shl shr concat address dereference send receive propagate attempt pipe truth text iterate index size"`
}

// RunRules say what runs and how it ends.
type RunRules struct {
	CallAsync         Choice          `doc:"call.async,required" oneof:"eager inline deferred none"`
	LoopSingle        Choice          `doc:"loop.single,required" oneof:"item key"`
	BindingSuccess    []string        `doc:"binding.success,required" oneof:"index conversion receive"`
	ReturnLast        Choice          `doc:"return.last,required" oneof:"none lambda single body"`
	FailureTypes      FailureTypes    `doc:"failure.types,required"`
	FailureOperations []string        `doc:"failure.operations,required" oneof:"null_member member index key divide convert present overflow iterate unpack unbound match membership type_test operand_type not_callable"`
	FailureEffect     Choice          `doc:"failure.effect,required" oneof:"throw abort"`
	BuildNames        map[string]bool `doc:"build.names,required"`
}

// ImportPath says how an import path names a file.
type ImportPath struct {
	By         Choice              `doc:"by,required" oneof:"relative package declared directory root include module"`
	Suffixes   []string            `doc:"suffixes"`   // tried in order after the path
	Replaces   map[string][]string `doc:"replaces"`   // what a written suffix may stand for, tried in order
	Bundled    []string            `doc:"bundled"`    // directories that hold copies of other packages by their paths
	Configured []string            `doc:"configured"` // starts of a path that the project's configuration gives a meaning
	Tests      []string            `doc:"tests"`      // ends of the names of files that are only built with the tests beside them
	Roots      []string            `doc:"roots"`      // names of directories that hold the packages of a project, by convention of its tools
	Ignored    []string            `doc:"ignored"`    // starts of the names of files that no build reads
	Versioned  bool                `doc:"versioned"`  // a last part such as v2 is a version, and the part before it the name
	Used       bool                `doc:"used"`       // an import that nothing in the file uses is an error
	Dynamic    []string            `doc:"dynamic"`    // functions that load a module whose name they are given
	Stated     string              `doc:"stated"`     // the annotation that names the file of a module
	Library    Library             `doc:"library"`
}

// TestOnly reports whether the build includes a file only with its directory's tests.
func (p *ImportPath) TestOnly(file string) bool {
	return slices.ContainsFunc(p.Tests, func(end string) bool { return strings.HasSuffix(file, end) })
}

// Library lists the modules that come with the language, so that another file
// with the name of one is not taken for it.
type Library struct {
	Version string   `doc:"version,required"` // of the language that the list is from
	Modules []string `doc:"modules,required"`
}

// ImportConflict says what two wildcards that supply one name mean.
type ImportConflict struct {
	Value    Choice `doc:"value,required" oneof:"error overloads last"`
	Function Choice `doc:"function,required" oneof:"error overloads last"`
	Type     Choice `doc:"type,required" oneof:"error overloads last"`
	Macro    Choice `doc:"macro,required" oneof:"error overloads last"`
}

// Implicit is what a file sees without writing an import. An ambient name is
// written in full, and its last part is what the file sees. One without a path
// belongs to the only module, if there is one.
type Implicit struct {
	Conflicts bool     `doc:"conflicts"` // a wildcard import that supplies the same name is an error, and does not win
	Modules   []string `doc:"modules"`
	Ambient   []string `doc:"ambient"`
}

// Anchors are the words that start a path at a fixed place.
type Anchors struct {
	Root   string `doc:"root"`   // the outermost module
	Self   string `doc:"self"`   // the module around the path
	Parent string `doc:"parent"` // the module around that one
}

// Exports says what a wildcard import supplies, and what others can name.
type Exports struct {
	List    string `doc:"list"`    // the variable that holds the names, such as __all__
	Hidden  string `doc:"hidden"`  // without a list, names that start with this are left out
	Capital bool   `doc:"capital"` // only names that start with a capital letter are visible outside
	Object  string `doc:"object"`  // the object whose members a file gives to those that load it
	Whole   string `doc:"whole"`   // the member that can put another value in the place of that object
}

// NamePath says how a full name is written.
type NamePath struct {
	Separator string `doc:"separator,required"`
	Root      string `doc:"root"` // what the full name of a declaration starts with
}

// Names says what gives all the names of something as a map, through which they
// can be set. A name without a module is a member of the object.
type Names struct {
	Module []string `doc:"module"` // of the file around the call
	Scope  []string `doc:"scope"`  // of the class or file around the call, if it states no object
	Object []string `doc:"object"` // of the object that the call is given, or whose member it is
	Reads  []string `doc:"reads"`  // the members of the map that change nothing
	Values []string `doc:"values"` // those that give out what it holds, which can change there
}

// Self names the current object, its base and its type.
type Self struct {
	Names          []string `doc:"names"`
	Base           []string `doc:"base"`
	Type           []string `doc:"type"`
	FirstParameter bool     `doc:"first_parameter"`
	Passes         []string `doc:"passes"`  // types that pass the members of what they hold on
	Shares         string   `doc:"shares"`  // the member of a class that holds what its objects share
	Static         []string `doc:"static"`  // annotations that make a method without an object
	Getter         string   `doc:"getter"`  // the member of a value in a class body that gives what reading its name gives
	Getters        []string `doc:"getters"` // types of the standard library that have it
}

// Construct says how an instance is made.
type Construct struct {
	By          []Choice `doc:"by,required" oneof:"keyword call member literal declaration"`
	Member      string   `doc:"member"`      // the member that makes one, such as new
	Functions   []string `doc:"functions"`   // functions that give an object of the type they get, such as builtin.new
	Constructor string   `doc:"constructor"` // the declaration that runs, such as initialize
	Allocator   string   `doc:"allocator"`   // a declaration that can give another object, such as __new__
	Meta        string   `doc:"meta"`        // the option of a class that names the type of the class itself
	Classes     []string `doc:"classes"`     // types whose instances are classes
	Maker       string   `doc:"maker"`       // the member of that type which runs when the class is called
	Values      []string `doc:"values"`      // types whose classes make an object of themselves of each value in their body
}

// FailureTypes is the tree of failure types a handler can name.
type FailureTypes struct {
	Root         string              `doc:"root,required"`
	Assertion    string              `doc:"assertion"` // empty when a failed assertion has no type
	Parents      map[string][]string `doc:"parents"`
	Aliases      map[string]string   `doc:"aliases"`       // alternative names for the same failure type
	Chosen       []string            `doc:"chosen"`        // types whose constructor gives one of the types below them if it gets two arguments or more
	TextArgument []string            `doc:"text_argument"` // types whose constructor renders a single text argument verbatim under text conversion
	Division     string              `doc:"division"`      // what a division of whole numbers by zero throws, if it has a type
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
	if err := s.check(n); err != nil {
		return nil, err
	}
	return s, nil
}

// Surfaces returns every surface in the order of their names.
func Surfaces() []*Surface { return surfaces }

// Unsupported describes a registered surface whose resolver still leaves names
// unresolved, derived directly from the live surface inventory.
type Unsupported struct {
	Name        string
	DisplayName string
	Extensions  []string
	Reason      string
}

// Waiting returns every surface that currently leaves names unresolved, with
// the non-empty reason declared in its surface file.
func Waiting() []Unsupported {
	var out []Unsupported
	for _, s := range surfaces {
		if s.Unresolved != "" {
			out = append(out, Unsupported{
				Name:        s.Name,
				DisplayName: s.DisplayName,
				Extensions:  s.Extensions,
				Reason:      s.Unresolved,
			})
		}
	}
	return out
}

// WaitingFor reports whether name belongs to a surface whose resolver currently
// leaves names unresolved.
func WaitingFor(name string) (Unsupported, bool) {
	s, ok := ForPath(name)
	if !ok || s.Unresolved == "" {
		return Unsupported{}, false
	}
	return Unsupported{
		Name:        s.Name,
		DisplayName: s.DisplayName,
		Extensions:  s.Extensions,
		Reason:      s.Unresolved,
	}, true
}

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
