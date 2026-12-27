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

func (s *snapshot) sourceLoss(path string) bool {
	return s.bad[path] || s.index != nil && s.index.Losses(path) > 0
}

// priorTests returns the base declarations and whether others may be
// hidden. Discovery failures are frozen before workers start. A parent that
// fails during lowering can also hide its nested tests.
func (s *snapshot) priorTests(path string, failed map[string]error) ([]*graph.Test, bool, error) {
	tests, err := s.lower(path)
	if err != nil {
		return nil, false, err
	}
	return tests, s.sourceLoss(path) || failed[path] != nil || slices.ContainsFunc(tests, (*graph.Test).Failed), nil
}

// A candidate can come from one file or several. The selected prior file
// is compared directly, so only other origins can make that decision open.
type origins map[string]string

func (m origins) add(key, path string) {
	if existing, ok := m[key]; ok && existing != path {
		path = ""
	}
	m[key] = path
}

func (m origins) other(key, from string) bool {
	path, ok := m[key]
	return ok && path != from
}

type candidateSources struct {
	families, content origins
	hidden            map[string]bool
}

func (m *candidateSources) possible(t *graph.Test, from string) bool {
	name := caseName(t)
	return m.hidden[t.Lang] || m.families.other(t.Lang+"\x00"+scopedKey(t, name), from)
}

// priorCandidates runs once, only when a test remains unpaired. Base
// discovery includes files outside the selection. Consult those registrations
// without lowering surviving files or retaining graphs from other workers.
func priorCandidates(old, current *snapshot, left, right map[fileKey]string, failed map[string]error) (*candidateSources, error) {
	out := &candidateSources{families: origins{}, content: origins{}, hidden: map[string]bool{}}
	var removed []string
	for path := range old.tracked {
		key := old.fileKey(path)
		if key.surface == "" {
			continue
		}
		dest := path
		if left[key] == path && right[key] != "" && movedAway(path, left, current) {
			dest = right[key]
		}
		if current.files[dest] == "" {
			if !current.tracked[path] || key.digest != "" {
				removed = append(removed, path)
			}
			continue
		}
		old.code[path].Unaccounted(current.code[dest], key.digest == current.files[dest], func(name string, container []string) {
			out.families.add(key.surface+"\x00"+familyKey(name, container), path)
			if dest != path {
				out.content.add(key.digest, path)
			}
		})
	}
	slices.Sort(removed)
	for _, path := range removed {
		key := old.fileKey(path)
		tests, incomplete, err := old.priorTests(path, failed)
		if err != nil {
			return nil, err
		}
		if key.digest != "" && (len(tests) > 0 || incomplete || len(old.code[path].OpenSites) > 0) {
			out.content.add(key.digest, path)
		}
		if incomplete {
			out.hidden[key.surface] = true
			continue
		}
		for _, t := range tests {
			name := caseName(t)
			out.families.add(t.Lang+"\x00"+scopedKey(t, name), path)
		}
	}
	return out, nil
}
