package engine

import (
	"errors"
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
	refused  map[string][]Unanalyzed
	errors   map[string][]Unanalyzed
}

// priorCandidates runs once, only when a test remains unpaired. Base
// discovery includes files outside the selection. Consult those registrations
// without lowering surviving files or retaining graphs from other workers.
func priorCandidates(old, current *snapshot, moves fileMoves, failed map[string]error) (*candidateSources, error) {
	out := &candidateSources{
		families: origins[familyOrigin]{},
		content:  origins[string]{},
		hidden:   map[string]bool{},
		refused:  map[string][]Unanalyzed{},
		errors:   map[string][]Unanalyzed{},
	}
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
		sites := moves.sitesBetween(old, current, path, dest)
		retained := matchDeclarations(current.code[dest].Registrations, before, sites.after, sites.before, func(f registrationFile, t *lifecycle.Test, body bool) candidateKey {
			if t.Parent != nil || t.Provisional || t.RowsUnknown || len(t.Rows) > 0 {
				return candidateKey{open: true}
			}
			at := f.siteKey(t.Declaration.Tree().Path(), t.Declaration.Span())
			return declaration(t.Name, t.Container(), at, t.SourceHash, body)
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
		if errors.Is(err, graph.ErrFileLimit) {
			out.refused[key.surface.OriginFamily] = append(out.refused[key.surface.OriginFamily], Unanalyzed{
				Path:   path,
				Reason: inBase + stripPathPrefix(path, err.Error()),
			})
			out.errors[key.surface.OriginFamily] = append(out.errors[key.surface.OriginFamily], fileRefusalError(path, inBase, err)...)
			if key.digest != "" {
				out.content.add(key.digest, path)
			}
			out.hidden[key.surface.OriginFamily] = true
			continue
		}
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
	sites     registrationSites
	tests     []*graph.Test
	paired    map[*graph.Test]*graph.Test
	uncertain bool
	unmatched map[*graph.Test]string
	refused   []Unanalyzed
	errors    []Unanalyzed
}

func sameBindings(a, b *graph.Test) bool {
	return a.RowKind == b.RowKind && slices.EqualFunc(a.Parameters, b.Parameters, func(x, y graph.Parameter) bool {
		return x.Name == y.Name && keyRole(x) == keyRole(y)
	})
}

// A positional row can grow without changing the formal inputs of the
// callback, while regrouping loop and callback producers or switching key
// roles changes them even at equal total width. Named rows can instead change
// which parameters they supply.
func changedBindings(a, b *graph.Test, sameFormals bool) bool {
	if a.RowKind != b.RowKind {
		return true
	}
	if a.RowKind == graph.SingleTest {
		return false
	}
	named := func(p graph.Parameter) bool { return p.Name != "" }
	if slices.ContainsFunc(a.Parameters, named) || slices.ContainsFunc(b.Parameters, named) {
		if sameBindings(a, b) {
			return false
		}
		return a.DeclarationHash != b.DeclarationHash
	}
	if !sameFormals {
		return true
	}
	if sameBindings(a, b) {
		return false
	}
	keyed := func(p graph.Parameter) bool { return keyRole(p) != "" }
	return slices.ContainsFunc(a.Parameters, keyed) || slices.ContainsFunc(b.Parameters, keyed)
}

type registration struct {
	siteKey
	family string
}

type enrollment struct {
	prior       *lifecycle.Test
	sameFormals bool
	sameOrder   bool
	crossed     bool
	enrolled    bool
	reason      string
}

func (sites registrationSites) inventory() (map[registration]enrollment, map[string]*graph.Test) {
	settled := map[registration]enrollment{}
	// A helper extraction changes the site, but leaves the family in play.
	// Nil means that the prior inputs cannot be distinguished.
	residual := map[string]*graph.Test{}
	for _, f := range []registrationFile{sites.before, sites.after} {
		for _, reg := range f.source.code[f.owner].Registrations {
			family := familyKey(reg.FullName(), reg.Container())
			at := registration{f.siteKey(reg.Declaration.Tree().Path(), reg.Declaration.Span()), family}
			entry := settled[at]
			if f.before {
				entry.sameOrder = entry.prior == nil
			} else if entry.sameOrder {
				entry.sameOrder = false
				if !entry.enrolled && entry.prior != nil {
					entry.sameOrder, entry.crossed = entry.prior.RowOrder(reg)
				}
			}
			entry.enrolled = !f.before
			if !at.fixed && reg.Parent == nil {
				if reg.RowsUnknown {
					residual[family] = nil
				} else if len(reg.Rows) > 0 {
					if f.before {
						entry.sameFormals = entry.prior == nil
						entry.prior = reg
					} else if entry.sameFormals {
						widths := entry.prior.RowArities()
						entry.sameFormals = len(widths) != 0 && slices.Equal(widths, reg.RowArities())
						if entry.sameFormals && f.enclosingFixed(reg) && externalRows(entry.prior, reg) {
							entry.reason = "dependency"
						}
					}
					settled[at] = entry
				}
				continue
			}
			if len(reg.Rows) > 0 {
				if f.before {
					entry.sameFormals = entry.prior == nil
				} else if entry.sameFormals && entry.prior != nil {
					widths := entry.prior.RowArities()
					entry.sameFormals = len(widths) != 0 && slices.Equal(widths, reg.RowArities())
				}
			}
			caller, open := f.caller(reg)
			switch {
			case open || entry.reason != "" || f.before && entry.prior != nil:
				entry.reason = "ambiguous"
			case f.before:
				entry.prior = reg
			case at.fixed && sites.before.source.code[sites.before.owner].Unavailable(at.path, at.start, at.end):
				entry.reason = "ambiguous"
			case at.path != reg.Declaration.Tree().Path() || entry.prior == nil && !caller.fixed:
				entry.reason = "added"
			case at.fixed || externalRows(entry.prior, reg):
				entry.reason = "dependency"
			default:
				entry.reason = "added"
			}
			settled[at] = entry
		}
	}
	return settled, residual
}

// pairFileTests aligns sites and pairs tests between one prior file and one
// current file, computing the positional-row inventory when needed.
func pairFileTests(old, current *snapshot, moves fileMoves, from, path string, before, after []*graph.Test) (registrationSites, map[registration]enrollment, map[string]*graph.Test, map[*graph.Test]*graph.Test) {
	sites := moves.sitesBetween(old, current, from, path)
	var settled map[registration]enrollment
	var residual map[string]*graph.Test
	if slices.ContainsFunc(after, positional) {
		settled, residual = sites.inventory()
	}
	return sites, settled, residual, pairTests(before, after, sites, settled)
}

func pairUntouchedTests(before, after []*graph.Test) map[*graph.Test]*graph.Test {
	type declKey struct {
		path       string
		start, end int
	}
	bByKey := make(map[declKey][]*graph.Test, len(before))
	for _, t := range before {
		k := declKey{t.Span.Path, t.Span.Start, t.Span.End}
		bByKey[k] = append(bByKey[k], t)
	}
	aByKey := make(map[declKey][]*graph.Test, len(after))
	for _, t := range after {
		k := declKey{t.Span.Path, t.Span.Start, t.Span.End}
		aByKey[k] = append(aByKey[k], t)
	}
	paired := make(map[*graph.Test]*graph.Test, len(after))
	for k, as := range aByKey {
		bs := bByKey[k]
		if len(bs) != len(as) || len(as) == 0 {
			continue
		}
		if len(as) == 1 {
			if bs[0].Path == as[0].Path && bs[0].Name == as[0].Name && bs[0].Lang == as[0].Lang {
				paired[as[0]] = bs[0]
			}
			continue
		}
		used := make([]bool, len(bs))
		group := make(map[*graph.Test]*graph.Test, len(as))
		complete := true
		for _, a := range as {
			matched := false
			for i, b := range bs {
				if !used[i] && graph.SameFacts(b, a) {
					used[i] = true
					group[a] = b
					matched = true
					break
				}
			}
			if !matched {
				complete = false
				break
			}
		}
		if complete {
			for a, b := range group {
				paired[a] = b
			}
		}
	}
	return paired
}

// pairFileTests aligns sites and pairs tests between one prior file and one
// current file, computing the positional-row inventory when needed.
func pairFileTests(old, current *snapshot, moves fileMoves, from, path string, before, after []*graph.Test) (registrationSites, map[registration]enrollment, map[string]*graph.Test, map[*graph.Test]*graph.Test) {
	sites := moves.sitesBetween(old, current, from, path)
	if from == path && old.files[path] != "" && old.files[path] == current.files[path] && !old.bad[path] && !current.bad[path] {
		if paired := pairUntouchedTests(before, after); len(paired) == len(after) {
			return sites, nil, nil, paired
		}
	}
	var settled map[registration]enrollment
	var residual map[string]*graph.Test
	if slices.ContainsFunc(after, positional) {
		settled, residual = sites.inventory()
	}
	return sites, settled, residual, pairTests(before, after, sites, settled)
}

// pair resolves shared uncertainty once per file. Identical bytes permit
// site comparisons. Across edits an unresolved row leaves its family open.
func (p *priorEvidence) pair(old, current *snapshot, moves fileMoves, from, path string, tests []*graph.Test, others func() (*candidateSources, error)) error {
	var settled map[registration]enrollment
	var residual map[string]*graph.Test
	p.sites, settled, residual, p.paired = pairFileTests(old, current, moves, from, path, p.tests, tests)
	if len(p.paired) == len(tests) || p.uncertain {
		return nil
	}
	sources, err := others()
	if err != nil {
		return err
	}
	p.unmatched = make(map[*graph.Test]string)
	domain := current.fileKey(path).surface.OriginFamily
	if sources.content.other(current.files[path], from) || sources.hidden[domain] {
		if sources.hidden[domain] {
			p.refused = append(p.refused, sources.refused[domain]...)
			p.errors = append(p.errors, sources.errors[domain]...)
		}
		// Other origins can veto novelty but cannot damage a local inventory.
		for _, t := range tests {
			if p.paired[t] == nil {
				p.unmatched[t] = "ambiguous"
			}
		}
		return nil
	}
	if settled == nil {
		settled, residual = p.sites.inventory()
	}
	// A nil entry denotes a prior key. Otherwise remember the first current
	// occurrence so a duplicate can withhold both candidates.
	seen := make(map[candidateKey]*graph.Test)
	permutations := make(map[registration]siteKey)
	// The same registration under a different helper path may be
	// an extraction or a copy. Only a file transfer proves the pairing.
	declared := origins[string]{}
	used := map[*graph.Test]bool{}
	for _, prior := range p.paired {
		used[prior] = true
	}
	for _, t := range p.tests {
		k := p.sites.before.candidate(t, false)
		declared.add(k.name, k.path)
		seen[k] = nil
		if !used[t] {
			seen[p.sites.before.candidate(t, true)] = nil
		} else if !k.open && !t.Unread() {
			continue
		}
		family := scopedKey(t, caseName(t))
		at := registration{k.siteKey, family}
		entry := settled[at]
		retained := k.fixed && entry.enrolled
		// A fixed call can draw both callback and table from elsewhere.
		// Its unused rows compete only at that site.
		if !used[t] && !k.open && !t.Unread() && (!retained || !entry.sameOrder) {
			if key := unorderedInputs(t, family); key != "" {
				scope := registration{family: key}
				if retained {
					scope.siteKey = k.siteKey
				}
				site := k.siteKey
				if prior, ok := permutations[scope]; ok && prior != site {
					site = siteKey{}
				}
				permutations[scope] = site
			}
		}
		// A helper can keep its definition after the owner stops calling it.
		if retained {
			if k.open || t.Unread() {
				settled[at] = enrollment{reason: "ambiguous", enrolled: true}
			}
			continue
		}
		prev, known := residual[family]
		if k.open || t.Unread() || known && (prev == nil || prev.DeclarationHash != t.DeclarationHash || !sameBindings(prev, t)) {
			residual[family] = nil
		} else {
			residual[family] = t
		}
	}
	for _, t := range tests {
		k := p.sites.after.candidate(t, false)
		if p.paired[t] != nil && k.fixed {
			continue
		}

		if first, exists := seen[k]; exists {
			if first != nil {
				p.unmatched[first] = "ambiguous"
			}
			if p.paired[t] == nil {
				p.unmatched[t] = "ambiguous"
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
		entry := settled[registration{k.siteKey, family}]
		p.unmatched[t] = entry.reason
		// Switching between a single test and rows changes the registration
		// even when an enclosing suite supplies the rows and the child is unchanged.
		prev, known := residual[family]
		open := known && (prev == nil || changedBindings(prev, t, entry.sameFormals))
		if !open && len(permutations) != 0 {
			key := unorderedInputs(t, family)
			site, found := permutations[registration{family: key}]
			_, local := permutations[registration{k.siteKey, key}]
			open = local || found && (!entry.sameOrder || site != k.siteKey)
		}
		_, possible := seen[p.sites.after.candidate(t, true)]
		if k.open || possible || declared.other(k.name, k.path) || k.fixed && p.unmatched[t] == "" || open || sources.families.other(familyOrigin{domain, family}, from) {
			p.unmatched[t] = "ambiguous"
		}
	}
	return nil
}

// enclosingFixed reports whether reg sits inside a unique, unchanged top-level
// statement aligned between base and current revisions (e.g., an enclosing
// suite call shifted by a sibling edit elsewhere in the file).
func (f registrationFile) enclosingFixed(reg *lifecycle.Test) bool {
	n := reg.Declaration
	if !n.Valid() {
		return false
	}
	for p := n.Parent(); p.Valid() && p.Parent().Valid(); p = p.Parent() {
		n = p
	}
	site := f.siteKey(n.Tree().Path(), n.Span())
	return site.fixed && !site.repeated
}

// A helper file edit need not edit the registration. An unchanged
// registration drawing its inputs elsewhere still has indirect additions.
func externalRows(prior, reg *lifecycle.Test) bool {
	if prior == nil || len(reg.Rows) == 0 {
		return false
	}
	for _, row := range reg.Rows {
		if !row.At.Valid() || row.At.Tree() == reg.Declaration.Tree() {
			return false
		}
	}
	return prior.SourceHash() == reg.SourceHash()
}

func (s *snapshot) localTables(path string, tests []*graph.Test) map[syntax.Span][]*graph.Test {
	counts := s.code[path].LocalTableSizes(path)
	rows := map[syntax.Span][]*graph.Test{}
	for _, t := range tests {
		if t.Path != path {
			continue
		}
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
	if p.uncertain || len(p.tests) == 0 || len(tests) == len(p.paired) {
		return nil
	}
	path := p.sites.after.owner
	if path == "" || p.sites.before.owner != path || old.files[path] != current.files[path] || current.sourceLoss(path) {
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
				out[b] = p.changeReason(old, current, prev, b, false)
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
