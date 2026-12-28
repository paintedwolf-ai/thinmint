package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A declaration can move between extensions of one surface. Equal bytes
// across different surfaces need not describe the same tests.
type fileKey struct {
	surface *language.Surface
	digest  string
}

func (s *snapshot) fileKey(path string) fileKey {
	if surface, ok := language.ForPath(path); ok {
		return fileKey{surface, s.files[path]}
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

// Transfers connect unique exact matches. Every path has at most one
// predecessor and one successor, so components are chains or exchanges.
type transfer struct{ from, to string }
type fileMoves map[string]transfer

func matchFiles(old, current *snapshot) fileMoves {
	m := fileMoves{}
	next := uniquePaths(current)
	for key, from := range uniquePaths(old) {
		to := next[key]
		if from == "" || to == "" || from == to {
			continue
		}
		m[from] = transfer{m[from].from, to}
		m[to] = transfer{from, m[to].to}
	}
	// A chain starting at a surviving edit describes copies. Keep its
	// same-path comparisons. A deletion starts a move through the chain.
	for path, edge := range m {
		if edge.from != "" || !current.tracked[path] {
			continue
		}
		for path != "" {
			to := m[path].to
			delete(m, path)
			path = to
		}
	}
	return m
}

// A path outside a transfer keeps its own comparison. Inside one, an
// occupied destination cannot also account for its displaced base file.
func (m fileMoves) at(path string) transfer {
	if edge, ok := m[path]; ok {
		return edge
	}
	return transfer{path, path}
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
type origins[K comparable] map[K]string

func (m origins[K]) add(key K, path string) {
	if existing, ok := m[key]; ok && existing != path {
		path = ""
	}
	m[key] = path
}

func (m origins[K]) other(key K, from string) bool {
	path, ok := m[key]
	return ok && path != from
}

// Related surfaces can suggest an origin, never prove a transfer.
type familyOrigin struct {
	domain, scope string
}

type candidateSources struct {
	families origins[familyOrigin]
	content  origins[string]
	hidden   map[string]bool
}

// priorCandidates runs once, only when a test remains unpaired. Base
// discovery includes files outside the selection. Consult those registrations
// without lowering surviving files or retaining graphs from other workers.
func priorCandidates(old, current *snapshot, moves fileMoves, failed map[string]error) (*candidateSources, error) {
	out := &candidateSources{families: origins[familyOrigin]{}, content: origins[string]{}, hidden: map[string]bool{}}
	var removed []string
	for path := range old.tracked {
		key := old.fileKey(path)
		if key.surface == nil {
			continue
		}
		dest := moves.at(path).to
		_, wasSource := old.files[path]
		_, isSource := current.files[path]
		// A retained nonregular entry is outside both source inventories.
		if !wasSource && !isSource && current.tracked[path] {
			continue
		}
		if dest == "" || current.files[dest] == "" && !isSource {
			removed = append(removed, path)
			continue
		}
		if old.missingDeclarations(path, failed) {
			// Unread bytes cannot prove retention, even with the same pathname.
			if key.digest != "" && key.digest == current.files[path] {
				continue
			}
			out.hidden[key.surface.OriginFamily] = true
			if key.digest != "" {
				out.content.add(key.digest, path)
			}
			continue
		}
		// A parent does not prove that its children ran, nor a table
		// that all its rows survived. Only match ordinary registrations.
		before := old.code[path].Registrations
		if len(before) == 0 {
			continue
		}
		fixed := key.digest == current.files[dest]
		retained := matchDeclarations(current.code[dest].Registrations, before, fixed, func(t *lifecycle.Test, body bool) candidateKey {
			if t.Parent != nil || t.Provisional || t.RowsUnknown || len(t.Rows) > 0 {
				return candidateKey{open: true}
			}
			if body {
				return byBody(t.Name, t.SourceHash())
			}
			return declaration(t.Name, t.Container(), t.Declaration.Span(), fixed)
		})
		for _, t := range before {
			if retained[t] != nil {
				continue
			}
			out.families.add(familyOrigin{key.surface.OriginFamily, familyKey(t.FullName(), t.Container())}, path)
			if key.digest != "" {
				out.content.add(key.digest, path)
			}
		}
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
			out.hidden[key.surface.OriginFamily] = true
			continue
		}
		for _, t := range tests {
			name := caseName(t)
			out.families.add(familyOrigin{key.surface.OriginFamily, scopedKey(t, name)}, path)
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

func sameBindings(a, b *graph.Test) bool {
	return slices.EqualFunc(a.Parameters, b.Parameters, func(x, y graph.Parameter) bool { return x.Name == y.Name })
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
	if p.uncertain {
		return nil
	}
	p.ambiguous = make(map[*graph.Test]bool)
	domain := current.fileKey(path).surface.OriginFamily
	if sources.content.other(current.files[path], from) || sources.hidden[domain] {
		// Other origins can veto novelty but cannot damage a local inventory.
		for _, t := range tests {
			if p.paired[t] == nil {
				p.ambiguous[t] = true
			}
		}
		return nil
	}
	var settled map[syntax.Span]bool
	// A nil family is open. Otherwise keep a prior named row as its binding domain.
	families := map[string]*graph.Test{}
	if fixed {
		settled = current.code[path].SettledSites(old.code[from])
	} else {
		mark := func(name string, scope []string) { families[familyKey(name, scope)] = nil }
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
				families[scopedKey(t, caseName(t))] = nil
			}
		} else if !fixed && len(t.Parameters) > 0 && t.Parameters[0].Name != "" {
			family := scopedKey(t, caseName(t))
			if prior, ok := families[family]; !ok {
				families[family] = t
			} else if prior != nil && !sameBindings(prior, t) {
				families[family] = nil
			}
		}
	}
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
		// If the declaration and binding keys both changed, novelty is unproved.
		prev, known := families[family]
		open := known && (prev == nil || prev.DeclarationHash != t.DeclarationHash && !sameBindings(prev, t))
		if k.open || fixed && !settled[registrationSite(t)] || open || sources.families.other(familyOrigin{domain, family}, from) {
			p.ambiguous[t] = true
		}
	}
	return nil
}

func (s *snapshot) localTables(path string, tests []*graph.Test) map[syntax.Span][]*graph.Test {
	counts := s.code[path].LocalTableSizes(path)
	rows := map[syntax.Span][]*graph.Test{}
	for _, t := range tests {
		site := registrationSite(t)
		if t.RowKind != graph.IndexedRow || t.Unread() {
			delete(counts, site)
		} else if counts[site] > 0 {
			rows[site] = append(rows[site], t)
		}
	}
	for site, group := range rows {
		if len(group) != counts[site] {
			delete(rows, site)
		}
	}
	return rows
}

// Compare the inventory of a complete table without transferring a verdict
// between unidentified rows. Reuse any individual comparisons in selection,
// including when the rest of the table differs.
func (p priorEvidence) tableChanges(old, current *snapshot, tests []*graph.Test) map[*graph.Test]string {
	if old == nil || p.uncertain || len(p.tests) == 0 || len(tests) == len(p.paired) {
		return nil
	}
	path := tests[0].Path
	if p.tests[0].Path != path || old.files[path] != current.files[path] || current.sourceLoss(path) {
		return nil
	}
	before := old.localTables(path, p.tests)
	out := map[*graph.Test]string{}
	for site, rows := range current.localTables(path, tests) {
		same := slices.EqualFunc(before[site], rows, func(a, b *graph.Test) bool {
			if prev := p.paired[b]; prev != nil {
				if prev != a {
					return false
				}
				out[b] = changeReason(old, current, prev, b, false)
				return out[b] == ""
			}
			return a.DeclarationHash == b.DeclarationHash && graph.SameFacts(a, b)
		})
		if same {
			for _, t := range rows {
				out[t] = ""
			}
		}
	}
	return out
}
