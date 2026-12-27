package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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

func (s *snapshot) missingDeclarations(path string, failed map[string]error) bool {
	return s.sourceLoss(path) || failed[path] != nil
}

// priorTests returns the base declarations and whether others may be
// hidden. Discovery failures are frozen before workers start. A parent that
// fails during lowering can also hide its nested tests.
func (s *snapshot) priorTests(path string, failed map[string]error) ([]*graph.Test, bool, error) {
	tests, err := s.lower(path)
	if err != nil {
		return nil, false, err
	}
	return tests, s.missingDeclarations(path, failed) || slices.ContainsFunc(tests, (*graph.Test).Failed), nil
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
		_, wasSource := old.files[path]
		_, isSource := current.files[path]
		// A retained nonregular entry is outside both source inventories.
		if !wasSource && !isSource && current.tracked[path] {
			continue
		}
		if current.files[dest] == "" && !isSource {
			removed = append(removed, path)
			continue
		}
		if old.missingDeclarations(path, failed) {
			// Unread bytes cannot prove retention, even with the same pathname.
			if key.digest != "" && key.digest == current.files[path] {
				continue
			}
			out.hidden[key.surface] = true
			if key.digest != "" {
				out.content.add(key.digest, path)
			}
			continue
		}
		old.code[path].Unaccounted(current.code[dest], key.digest == current.files[dest], func(name string, container []string) {
			out.families.add(key.surface+"\x00"+familyKey(name, container), path)
			if key.digest != "" {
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

// priorEvidence can withhold a claim about an unpaired declaration. A
// positively paired test keeps its own comparison even on an incomplete file.
type priorEvidence struct {
	tests     []*graph.Test
	paired    map[*graph.Test]*graph.Test
	uncertain bool
	ambiguous map[*graph.Test]bool
}

// pair resolves shared uncertainty once per file. Identical bytes permit
// site comparisons. Across edits an unresolved row leaves its family open.
func (p *priorEvidence) pair(old, current *snapshot, from, path string, tests []*graph.Test, others func() (*candidateSources, error)) error {
	fixed := old.files[from] != "" && old.files[from] == current.files[path]
	p.paired = pairTests(p.tests, tests, fixed)
	if len(p.paired) == len(tests) {
		return nil
	}
	sources, err := others()
	if err != nil {
		return err
	}
	if p.uncertain || sources.content.other(current.files[path], from) || sources.hidden[tests[0].Lang] {
		p.uncertain = true
		return nil
	}
	var settled map[syntax.Span]bool
	families := map[string]bool{}
	if fixed {
		settled = current.code[path].SettledSites(old.code[from])
	} else {
		mark := func(name string, scope []string) { families[familyKey(name, scope)] = true }
		old.code[from].OpenRows(mark)
		current.code[path].OpenRows(mark)
	}
	// A nil entry denotes a prior key. Otherwise remember the first current
	// occurrence so a duplicate can withhold both candidates.
	seen := make(map[candidateKey]*graph.Test)
	for _, t := range p.tests {
		k := candidate(t, fixed)
		seen[k] = nil
		if k.open || t.Unread() {
			if fixed {
				settled[registrationSite(t)] = false
			} else {
				families[scopedKey(t, caseName(t))] = true
			}
		}
	}
	p.ambiguous = make(map[*graph.Test]bool)
	for _, t := range tests {
		if p.paired[t] != nil && fixed {
			continue
		}
		k := candidate(t, fixed)
		if first, exists := seen[k]; exists {
			if first != nil {
				p.ambiguous[first] = true
			}
			if p.paired[t] == nil {
				p.ambiguous[t] = true
			}
			continue
		}
		if p.paired[t] != nil {
			// A fallback match by body can still have a same-named sibling.
			seen[k] = nil
			continue
		}
		seen[k] = t
		family := scopedKey(t, caseName(t))
		if k.open || fixed && !settled[registrationSite(t)] || families[family] || sources.families.other(t.Lang+"\x00"+family, from) {
			p.ambiguous[t] = true
		}
	}
	return nil
}
