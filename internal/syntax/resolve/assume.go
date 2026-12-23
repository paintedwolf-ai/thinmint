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

const linearDedupLimit = 16

// Assumptions is an owned, deduplicated list of assumptions in first-seen order.
type Assumptions struct {
	list []Assumption
	seen map[Assumption]struct{}
}

// Add records each assumption not already present, preserving first-seen order.
func (s *Assumptions) Add(more ...Assumption) {
	if len(more) == 0 {
		return
	}
	if s.seen == nil && len(s.list)+len(more) > linearDedupLimit {
		s.seen = make(map[Assumption]struct{}, len(s.list)+len(more))
		for _, a := range s.list {
			s.seen[a] = struct{}{}
		}
	}
	if s.seen != nil {
		for _, a := range more {
			if _, ok := s.seen[a]; !ok {
				s.seen[a] = struct{}{}
				s.list = append(s.list, a)
			}
		}
		return
	}
	for _, a := range more {
		if !slices.Contains(s.list, a) {
			s.list = append(s.list, a)
		}
	}
}

// Items returns a borrowed read-only view of the recorded assumptions in
// first-seen order. Callers must not mutate the returned slice or its backing
// storage, which would desynchronize the internal index.
func (s *Assumptions) Items() []Assumption { return s.list }

// Len reports how many distinct assumptions are recorded.
func (s *Assumptions) Len() int { return len(s.list) }

// Truncate discards assumptions from index n onward and returns an independent
// copy of the removed suffix.
func (s *Assumptions) Truncate(n int) []Assumption {
	if n >= len(s.list) {
		return nil
	}
	suffix := slices.Clone(s.list[n:])
	if s.seen != nil {
		for _, a := range suffix {
			delete(s.seen, a)
		}
	}
	s.list = s.list[:n]
	return suffix
}

// also merges two immutable assumption slices without mutating list's backing array.
func also(list, more []Assumption) []Assumption {
	if len(more) == 0 {
		return list
	}
	copied := false
	if len(list)+len(more) <= linearDedupLimit {
		for i, a := range more {
			if slices.Contains(list, a) {
				continue
			}
			if !copied {
				out := make([]Assumption, len(list), len(list)+len(more)-i)
				copy(out, list)
				list, copied = out, true
			}
			list = append(list, a)
		}
		return list
	}
	seen := make(map[Assumption]struct{}, len(list)+len(more))
	for _, a := range list {
		seen[a] = struct{}{}
	}
	for i, a := range more {
		if _, ok := seen[a]; ok {
			continue
		}
		if !copied {
			out := make([]Assumption, len(list), len(list)+len(more)-i)
			copy(out, list)
			list, copied = out, true
		}
		seen[a] = struct{}{}
		list = append(list, a)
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
	q.relied = Assumptions{}
	out := answer()
	q.relied = before
	return out
}
