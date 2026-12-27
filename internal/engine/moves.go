package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// A declaration can move between extensions of one surface. Equal bytes
// across different surfaces need not describe the same tests.
type fileKey struct {
	surface, digest string
}

func (s *snapshot) fileKey(path string) fileKey {
	if surface, ok := language.ForPath(path); ok {
		return fileKey{surface.Name, s.files[path]}
	}
	return fileKey{}
}

func uniquePaths(s *snapshot) map[fileKey]string {
	m := map[fileKey]string{}
	for path := range s.files {
		key := s.fileKey(path)
		if key.digest == "" {
			continue
		}
		if _, ok := m[key]; ok {
			m[key] = ""
		} else {
			m[key] = path
		}
	}
	return m
}

// movedAway reports whether the base file at path was deleted or took part in
// an exact exchange of contents. A surviving edited source is a copy.
func movedAway(path string, left map[fileKey]string, current *snapshot) bool {
	if !current.tracked[path] {
		return true
	}
	source := left[current.fileKey(path)]
	return source != "" && source != path
}

// priorTests returns the base declarations and whether others may be
// hidden. Discovery failures are frozen before workers start. A parent that
// fails during lowering can also hide its nested tests.
func (s *snapshot) priorTests(path string, failed map[string]error) ([]*graph.Test, bool, error) {
	tests, err := s.lower(path)
	if err != nil {
		return nil, false, err
	}
	lost := s.index != nil && s.index.Losses(path) > 0
	return tests, s.bad[path] || failed[path] != nil || lost || slices.ContainsFunc(tests, (*graph.Test).Failed), nil
}

type removedTests struct {
	keys    map[string]bool
	hidden  map[string]bool
	content map[string]bool
}

func (m *removedTests) possible(surface, key string) bool {
	return m != nil && (m.hidden[surface] || m.keys[surface+"\x00"+key])
}

// At a new path an unmatched test may have another origin even if
// the file has an exact match.
func removedDeclarations(old, current *snapshot, left, right map[fileKey]string, failed map[string]error) (*removedTests, error) {
	out := &removedTests{keys: map[string]bool{}, hidden: map[string]bool{}, content: map[string]bool{}}
	// A nonregular source is tracked but has no digest. A readable
	// source replaced by a link may have moved even if its name remains.
	var candidates []string
	for path := range old.tracked {
		if current.tracked[path] && (current.files[path] != "" || old.files[path] == "") {
			continue
		}
		key := old.fileKey(path)
		if key.surface == "" {
			continue
		}
		if dest := right[key]; left[key] == path && dest != "" && !current.tracked[path] && old.code[path].SameRegistrations(current.code[dest]) {
			continue
		}
		candidates = append(candidates, path)
	}
	slices.Sort(candidates)
	for _, path := range candidates {
		key := old.fileKey(path)
		tests, incomplete, err := old.priorTests(path, failed)
		if err != nil {
			return nil, err
		}
		// Identical bytes can carry a test across surfaces without proving
		// that the two adapters describe the same declaration.
		if key.digest != "" && (len(tests) > 0 || incomplete || len(old.code[path].OpenSites) > 0) {
			out.content[key.digest] = true
		}
		if incomplete {
			out.hidden[key.surface] = true
			continue
		}
		for _, t := range tests {
			out.keys[t.Lang+"\x00"+pairKey(t)] = true
		}
	}
	return out, nil
}
