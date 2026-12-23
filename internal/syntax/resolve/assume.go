package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Assumes is what an answer takes for granted. The list is closed.
type Assumes string

const (
	PathNamesPackage  Assumes = "the package has the name that its path ends with"
	DirectorySearched Assumes = "imports are searched in the directory"
	CodeRan           Assumes = "the code that gives it a meaning ran"
	ImportSupplies    Assumes = "a wildcard import whose names are not known supplies it"
	ImportLacks       Assumes = "this import does not supply the name as well"
	NoImportSupplies  Assumes = "no wildcard import supplies the name"
	TypeLacks         Assumes = "the type of the object has no member of this name"
	HolderLacks       Assumes = "the type that holds the object has no member of this name"
	BaseLacks         Assumes = "a base that is not known in full does not declare it"
	BaseKeepsValues   Assumes = "a base from outside leaves the values in the body of the class as written"
	ClassLacks        Assumes = "the class that takes in the module does not declare it"
	BlockObject       Assumes = "the block makes the members of the object that the code runs on"
	SameObject        Assumes = "the block runs on the same object"
	FileLoaded        Assumes = "the file is loaded"
	FileNotLoaded     Assumes = "the file that declares it too is not loaded"
	LibraryNamed      Assumes = "the package of this name is the one in the tree"
	StreamKept        Assumes = "code that may not run with the test, or was not read, does not replace what the output goes to"
	AnnotationKeeps   Assumes = "the annotation gives back what it marks"
	SetsElsewhere     Assumes = "a call that sets a member whose name or object is not known does not set this one"
	OperatorPlain     Assumes = "an operator that a base from outside can define checks and changes nothing"
)

// Assumption is what an answer relies on without evidence in the source.
type Assumption struct {
	Reason Assumes
	Name   string
	At     syntax.Node
}

func also(list, more []Assumption) []Assumption {
	for _, a := range more {
		if !slices.Contains(list, a) {
			list = append(slices.Clip(list), a)
		}
	}
	return list
}

func (id Identity) assuming(more []Assumption) Identity {
	if id.Outcome != Unknown {
		id.Assumed = also(id.Assumed, more)
	}
	return id
}

func (id Identity) assumes(reason Assumes) bool {
	return slices.ContainsFunc(id.Assumed, func(a Assumption) bool { return a.Reason == reason })
}

// aside answers a question whose answer is remembered for others. What it
// relies on is a part of that answer, and not of the one that led to it.
func aside[T any](q *asker, answer func() T) T {
	before := q.relied
	out := answer()
	q.relied = before
	return out
}
