package engine

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type Options struct {
	Direct                  bool
	Diagnostics             bool
	RequireExamples         bool
	RequireSurfaces         bool
	OrderByClaim            bool
	Paths                   []string
	Workers, Limit          int
	Base, Severity, Explain string
	Rules                   []string
	// Acknowledgements and BaseAcknowledgements are explicit operator-supplied
	// finding ID -> reason maps decoded by the CLI. Never auto-loaded by Scan.
	Acknowledgements     map[string]string
	BaseAcknowledgements map[string]string
	// Dir overrides the working directory used to open the Git work tree.
	// Empty uses the process working directory.
	Dir string
	// Frameworks holds the convention tables. Nil means the builtin tables.
	Frameworks *frameworks.Set
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:24]
}

var levels = map[string]int{"high": 3, "medium": 2, "low": 1}

func higher(x, y string) string {
	if levels[x] > levels[y] {
		return x
	}
	return y
}

func newReport(catalog string) *Report {
	return &Report{
		baseFindingIDs: map[string]bool{},
		unprovenNew:    map[string]bool{},
		Run: Run{
			Catalog:   catalog,
			Unknowns:  UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}},
			Before:    map[string]int{},
			After:     map[string]int{},
			Languages: map[string]int{},
		},
		Groups: []*Group{},
	}
}

func newScanStorage() *syntax.Storage {
	return syntax.NewStorage(syntax.StorageLimit, syntax.ArrayLimit)
}

func Scan(p *query.Plan, o Options) (*Report, error) {
	return scan(p, o, newScanStorage(), graph.FileLimit)
}

func scan(p *query.Plan, o Options, storage *syntax.Storage, fileLimit uint64) (*Report, error) {
	if o.Direct && o.Base == "" {
		return nil, fmt.Errorf("--direct requires --changed")
	}
	if levels[o.Severity] == 0 {
		return nil, fmt.Errorf("invalid severity %q (expected low, medium or high)", o.Severity)
	}
	if o.Limit < 0 {
		return nil, fmt.Errorf("invalid limit %d (expected 0 or greater)", o.Limit)
	}
	for _, id := range o.Rules {
		if !slices.ContainsFunc(p.Rules, func(r query.Rule) bool { return id == r.ID }) {
			return nil, fmt.Errorf("unknown rule %q", id)
		}
	}
	base, e := commitRevision(o.Dir, o.Base)
	if e != nil {
		return nil, e
	}
	r := newReport(p.Digest)
	r.Run.Schema = "thinmint.report/v1"
	r.Run.Version = Version
	r.Run.OperatorVersion = "1"
	r.Run.Frameworks = o.Frameworks.Digest()
	r.Run.Base = base
	var current, old *snapshot
	var prior *index.Revision
	current, e = snapshotOf(o.Dir, "", o.Paths, o.Workers, o.Frameworks, nil, storage)
	if e != nil {
		return nil, e
	}
	if base != "" {
		old, e = snapshotOf(o.Dir, base, nil, o.Workers, o.Frameworks, current, storage)
		if e != nil {
			return nil, e
		}
		prior = old.index.Open()
		old.discover(prior, fileLimit, true)
		current.named.includeDeleted(current.files, old.files)
		for _, w := range old.warnings {
			r.Run.Warnings = append(r.Run.Warnings, "base "+w)
		}
	}
	open := current.index.Open()
	if prior != nil {
		defer open.ShareAnswers(prior)()
	}
	current.discover(open, fileLimit, old != nil)
	r.Run.Files = len(current.files)
	r.Run.Support = current.support
	r.Run.Source = current.digest
	r.Run.Warnings = append(r.Run.Warnings, current.warnings...)
	var moves fileMoves
	if old != nil && !current.sameInputs(old) {
		moves = matchFiles(old, current)
	}
	if err := r.analyzeFiles(p, o, current, old, moves); err != nil {
		return nil, err
	}
	if e = current.recordSelection(&r.Run, o, old, moves); e != nil {
		return nil, e
	}
	if base == "" {
		uncommitted, warnings, err := checkUncommittedTestChanges(o, current, storage)
		if err != nil {
			return nil, err
		}
		r.Run.UncommittedTestChanges = uncommitted
		r.Run.Warnings = append(r.Run.Warnings, warnings...)
	}
	r.Run.recordErrors(current, old)
	r.Run.finishCuts()
	r.sortGroups(o)
	slices.SortFunc(r.Resolved, func(a, b ResolvedFinding) int {
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Line != b.Span.Line {
			return a.Span.Line - b.Span.Line
		}
		if a.RuleID != b.RuleID {
			return strings.Compare(a.RuleID, b.RuleID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(r.NewlyUnresolved, func(a, b UnresolvedChange) int {
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Line != b.Span.Line {
			return a.Span.Line - b.Span.Line
		}
		return strings.Compare(a.Test, b.Test)
	})
	// Compute acknowledgements and gate verdict over the full unfiltered
	// selection BEFORE applying presentation filters (--severity, --rule,
	// --explain, --limit) so display filters never suppress gating or fabricate
	// stale acknowledgements.
	if len(o.Acknowledgements) != 0 {
		complete := o.Base == "" && o.Explain == "" && current.completeCoverage(&r.Run)
		r.ApplyAcknowledgements(o.Acknowledgements, o.BaseAcknowledgements, complete)
	}
	r.fullGated = r.GateFindings(o.Base != "")
	r.fullGatedSet = true
	r.applyPresentationFilters(o)
	r.sortGroups(o)
	if o.Limit > 0 && len(r.Groups) > o.Limit {
		r.Run.OmittedGroups = len(r.Groups) - o.Limit
		r.Groups = r.Groups[:o.Limit]
	}
	for _, g := range r.Groups {
		r.Run.After[g.Severity]++
	}
	if o.Explain != "" && len(r.Groups) == 0 {
		return nil, fmt.Errorf("unknown or stale finding ID, use the ID beside a finding or groups[].findings[].id in JSON")
	}
	return r, nil
}

// The digest includes tracked paths and every source, import and runner
// input, even outside the selection. Unread inputs cannot prove equality.
func (s *snapshot) sameInputs(old *snapshot) bool {
	return old != nil && s.digest != "" && s.digest == old.digest && len(s.bad)+len(old.bad) == 0
}

// headCandidatesForUncommittedCheck returns the sorted list of source files
// within current's selection whose HEAD blob differs from the working tree.
func headCandidatesForUncommittedCheck(current *snapshot, headEntries map[string]blobMeta, headBad map[string]bool) []string {
	var out []string
	for p, entry := range headEntries {
		if _, source := language.ForPath(p); !source {
			continue
		}
		if (entry.oid != current.oids[p] || headBad[p] != current.bad[p]) && current.named.covering(p, func(*coverage) {}) {
			out = append(out, p)
		}
	}
	for p := range headBad {
		if _, seen := headEntries[p]; seen {
			continue
		}
		if _, source := language.ForPath(p); !source {
			continue
		}
		if headBad[p] != current.bad[p] && current.named.covering(p, func(*coverage) {}) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

var errFoundHeadTest = errors.New("found test at HEAD")

type blobBatchReader func(dir string, count int, source func(int) (string, int), emit func(int, []byte) error) error

func readHeadSettings(dir string, entries map[string]blobMeta, headBad map[string]bool, settingPaths []string, readBlobs blobBatchReader) runnerSettings {
	var headSettings runnerSettings
	var toRead []string
	for _, sp := range settingPaths {
		if headBad[sp] {
			headSettings.add(sp, nil)
			continue
		}
		if e, ok := entries[sp]; ok && e.oid != "" {
			toRead = append(toRead, sp)
		} else {
			headSettings.add(sp, nil)
		}
	}
	if len(toRead) == 0 {
		return headSettings
	}
	seen := make(map[string]bool, len(toRead))
	_ = readBlobs(dir, len(toRead),
		func(i int) (string, int) {
			e := entries[toRead[i]]
			return e.oid, e.size
		},
		func(i int, b []byte) error {
			sp := toRead[i]
			seen[sp] = true
			if b == nil {
				b = []byte{}
			}
			headSettings.add(sp, b)
			return nil
		},
	)
	for _, sp := range toRead {
		if !seen[sp] {
			headSettings.add(sp, nil)
		}
	}
	return headSettings
}

func checkUncommittedTestChanges(o Options, current *snapshot, storage *syntax.Storage) (bool, []string, error) {
	return checkUncommittedTestChangesWithBlobs(o, current, storage, blobs)
}

func checkUncommittedTestChangesWithBlobs(o Options, current *snapshot, storage *syntax.Storage, readBlobs blobBatchReader) (bool, []string, error) {
	head, err := commitRevision(o.Dir, "HEAD")
	if err != nil || head == "" {
		return false, nil, nil
	}
	headEntries, headBad, err := baseTreeOIDs(o.Dir, head, o.Frameworks)
	if errors.Is(err, ErrIncompleteListing) {
		return false, nil, err
	}
	if err != nil {
		return false, nil, nil
	}
	for p := range current.files {
		if current.selected[p] && current.code[p].Tests && (headEntries[p].oid != current.oids[p] || headBad[p] != current.bad[p]) {
			return true, nil, nil
		}
	}
	headChanged := headCandidatesForUncommittedCheck(current, headEntries, headBad)
	if len(headChanged) == 0 {
		return false, nil, nil
	}
	set := o.Frameworks
	if set == nil {
		set = frameworks.Builtin()
	}
	neededDirs := map[string]bool{}
	for _, p := range headChanged {
		for dir := path.Dir(p); ; dir = path.Dir(dir) {
			if neededDirs[dir] {
				break
			}
			neededDirs[dir] = true
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	settingSeen := map[string]bool{}
	var headSettingPaths []string
	for p := range headEntries {
		if set.Configures(p) && neededDirs[path.Dir(p)] {
			settingSeen[p] = true
			headSettingPaths = append(headSettingPaths, p)
		}
	}
	for p := range headBad {
		if set.Configures(p) && neededDirs[path.Dir(p)] && !settingSeen[p] {
			settingSeen[p] = true
			headSettingPaths = append(headSettingPaths, p)
		}
	}
	slices.Sort(headSettingPaths)
	headSettings := readHeadSettings(current.root.dir, headEntries, headBad, headSettingPaths, readBlobs)

	var warnings []string
	warn := func(p string) {
		warnings = append(warnings, fmt.Sprintf("%s: could not determine whether it held tests at HEAD", display.Path(p)))
	}
	judge := func(p string, data []byte) bool {
		code, err := classifyBlob(p, data, set, headSettings, storage)
		if err != nil {
			warn(p)
			return false
		}
		if code.Tests {
			return true
		}
		if !code.Known {
			if _, existsNow := current.files[p]; !existsNow {
				warn(p)
				return false
			}
			curData, err := current.root.workingFile(p)
			if err != nil {
				warn(p)
				return false
			}
			curCode, err := classifyBlob(p, curData, set, current.named.workingSettings(current.root), storage)
			if err != nil {
				warn(p)
				return false
			}
			if curCode.Known && !curCode.Tests {
				warn(p)
			}
		}
		return false
	}

	var streamPaths []string
	for _, p := range headChanged {
		if !headBad[p] && headEntries[p].oid != "" {
			streamPaths = append(streamPaths, p)
		}
	}
	visited := make(map[string]bool, len(streamPaths))
	var streamErr error
	if len(streamPaths) > 0 {
		streamErr = readBlobs(current.root.dir, len(streamPaths),
			func(i int) (string, int) {
				e := headEntries[streamPaths[i]]
				return e.oid, e.size
			},
			func(i int, b []byte) error {
				p := streamPaths[i]
				visited[p] = true
				if judge(p, b) {
					return errFoundHeadTest
				}
				return nil
			},
		)
	}
	if errors.Is(streamErr, errFoundHeadTest) {
		return true, warnings, nil
	}
	for _, p := range headChanged {
		if headBad[p] || headEntries[p].oid == "" {
			warn(p)
			continue
		}
		if visited[p] {
			continue
		}
		if streamErr != nil {
			if fallback, err := blob(current.root.dir, headEntries[p].oid); err == nil {
				if judge(p, fallback) {
					return true, warnings, nil
				}
				continue
			}
		}
		warn(p)
	}
	return false, warnings, nil
}

func fileRefusalError(path, prefix string, err error) []Unanalyzed {
	var stop *graphlower.FileRefusal
	if errors.As(err, &stop) && stop.FirstDefect != "" {
		return []Unanalyzed{{Path: path, Reason: prefix + stop.FirstDefect}}
	}
	return nil
}

func fileRefusalReport(path string, err error) *Report {
	return &Report{Run: Run{
		UnanalyzedPaths: []Unanalyzed{{Path: path, Reason: stripPathPrefix(path, err.Error())}},
		Errors:          fileRefusalError(path, "", err),
	}}
}

// Combine reports in path order so scheduling never affects output.
func (r *Report) analyzeFiles(p *query.Plan, o Options, current, old *snapshot, moves fileMoves) error {
	if current.sameInputs(old) {
		refused, errs, err := current.coverIdentical()
		r.Run.UnanalyzedPaths = append(r.Run.UnanalyzedPaths, refused...)
		r.Run.Errors = append(r.Run.Errors, errs...)
		return err
	}
	paths := slices.Sorted(maps.Keys(current.selected))
	reports := make([]*Report, len(paths))
	baseRefused := make([]string, len(paths))
	var loss []parseCoverage
	if current.parsing != nil {
		loss = make([]parseCoverage, len(paths))
	}
	workers := o.Workers
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	var failed map[string]error
	if old != nil && old.failed != nil {
		failed = old.failed()
	}
	var work []int
	for i, path := range paths {
		if c := current.code[path]; c.Known && !c.Tests {
			continue
		}
		work = append(work, i)
	}
	others := sync.OnceValues(func() (*candidateSources, error) { return priorCandidates(old, current, moves, failed) })
	err := runFiles(work, workers, func(i int) error {
		path := paths[i]
		if old == nil {
			part, lost, err := current.fullFile(path, p, o)
			if errors.Is(err, graph.ErrFileLimit) {
				reports[i] = fileRefusalReport(path, err)
				return nil
			}
			reports[i] = part
			if loss != nil && lost {
				loss[i] = newLoss
			}
			return err
		}
		tests, err := current.lower(path)
		if errors.Is(err, graph.ErrFileLimit) {
			reports[i] = fileRefusalReport(path, err)
			return nil
		}
		if err != nil {
			return err
		}
		var prior priorEvidence
		from := moves.at(path).from
		if len(tests) != 0 {
			part := newReport(p.Digest)
			var baseErr error
			if part.guardedFile(path, func() {
				prior.tests, prior.uncertain, err = old.priorTests(from, failed)
				if errors.Is(err, graph.ErrFileLimit) {
					part.Run.Errors = append(part.Run.Errors, fileRefusalError(from, inBase, err)...)
					baseErr, err = err, nil
					prior.tests, prior.uncertain = nil, true
				} else if err != nil {
					return
				}
				if err = prior.pair(old, current, moves, from, path, tests, others); err != nil {
					return
				}
				part.Run.UnanalyzedPaths = append(part.Run.UnanalyzedPaths, prior.refused...)
				part.Run.Errors = append(part.Run.Errors, prior.errors...)
				part.compareFile(p, o, current, old, path, tests, prior)
			}) {
				reports[i] = part
			} else {
				reports[i] = &Report{Run: Run{Errors: part.Run.Errors}}
			}
			if baseErr != nil {
				baseRefused[i] = baseErr.Error()
			}
			if err != nil {
				return fmt.Errorf(inBase+"%w", err)
			}
		}
		if loss != nil && current.lostTests(path, tests) {
			loss[i] = newLoss
			if current.sameCoverage(old, path, path) && from == path && old.lostTests(path, prior.tests) {
				loss[i] = existingLoss
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, reason := range baseRefused {
		if reason != "" {
			from := moves.at(paths[i]).from
			old.bad[from] = true
			old.unread[from] = reason
		}
	}
	seenBaseErrors := map[Unanalyzed]bool{}
	for i, part := range reports {
		if loss != nil && loss[i] != readable {
			current.parsing[paths[i]] = loss[i]
		}
		if part == nil {
			continue
		}
		a, b := &r.Run, part.Run
		a.Tests += b.Tests
		a.Checks += b.Checks
		a.Skipped += b.Skipped
		a.Unrecognized += b.Unrecognized
		a.Unresolved += b.Unresolved
		a.Unknown += b.Unknown
		a.Truncated += b.Truncated
		a.GateCuts = append(a.GateCuts, b.GateCuts...)
		for limit, c := range b.cuts {
			a.addCut(limit, c.first, slices.Collect(maps.Keys(c.tests))...)
		}
		a.Warnings = append(a.Warnings, b.Warnings...)
		for _, e := range b.Errors {
			if strings.HasPrefix(e.Reason, inBase) {
				if seenBaseErrors[e] {
					continue
				}
				seenBaseErrors[e] = true
			}
			a.Errors = append(a.Errors, e)
		}
		a.UnanalyzedPaths = append(a.UnanalyzedPaths, b.UnanalyzedPaths...)
		for k, v := range b.Unknowns.Extents {
			a.Unknowns.Extents[k] += v
		}
		for k, v := range b.Unknowns.Causes {
			a.Unknowns.Causes[k] += v
		}
		for k, v := range b.Unknowns.Open {
			a.Unknowns.wait(k, v)
		}
		for k, v := range b.Before {
			a.Before[k] += v
		}
		for k, v := range b.Languages {
			a.Languages[k] += v
		}
		r.Diagnostics = append(r.Diagnostics, part.Diagnostics...)
		r.Groups = append(r.Groups, part.Groups...)
		r.Resolved = append(r.Resolved, part.Resolved...)
		r.NewlyUnresolved = append(r.NewlyUnresolved, part.NewlyUnresolved...)
		for id := range part.baseFindingIDs {
			r.baseFindingIDs[id] = true
		}
		for id := range part.unprovenNew {
			r.unprovenNew[id] = true
		}
	}
	return nil
}

// Stop assigning files on refusal. Earlier jobs already assigned must finish
// so that the reported error follows path order even with several workers.
func runFiles(work []int, workers int, run func(int) error) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, first := 0, len(work)
	var err error
	for range min(workers, len(work)) {
		wg.Go(func() {
			for {
				mu.Lock()
				if next >= first {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()
				if e := run(work[i]); e != nil {
					mu.Lock()
					if i < first {
						first, err = i, e
					}
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	return err
}

type selectedTest struct {
	test, prev *graph.Test
	group      *Group
}

func (r *Report) compareFile(p *query.Plan, o Options, current, old *snapshot, owner string, tests []*graph.Test, prior priorEvidence) {
	ids := identify(tests, owner)
	selected, groups := r.selectTests(o, current, old, tests, prior, ids)
	r.evaluateTests(p, o, current, old, tests, prior, selected)
	// What was found before a defect stands, but no longer fails a gate.
	for t := range r.failed {
		if g := groups[t]; g != nil {
			g.Incomplete = true
		}
	}
	r.collectGroups(o, selected)
}

func (r *Report) selectTests(o Options, current, old *snapshot, tests []*graph.Test, prior priorEvidence, ids map[*graph.Test]caseIdentity) ([]selectedTest, map[*graph.Test]*Group) {
	var selected []selectedTest
	warned := map[string]bool{}
	groups := map[*graph.Test]*Group{}
	counts := map[string]int{}
	tables := prior.tableChanges(old, current, tests)
	for _, t := range tests {
		prev := prior.paired[t]
		reason, known := tables[t]
		if !known {
			reason = prior.changeReason(old, current, prev, t, prior.uncertain)
		}
		key := scopedKey(t, t.Name)
		counts[key]++
		if reason == "ambiguous" {
			r.Run.warnOnce(warned, fmt.Sprintf("%s:%d: no unique comparable base", display.Path(t.Path), t.Line))
		}
		if reason == "" || o.Direct && reason != "added" && reason != "modified" {
			continue
		}

		r.count(t)
		identity := ids[t]
		r.Run.recordStops(t.Span, t.Cost.Limits, identity.id, warned)
		g := testGroup(t, identity)
		g.Change = reason
		g.AmbiguousBase = reason == "ambiguous"
		g.ID = identity.id
		g.Test = testLabel(t.Name, counts[key])
		groups[t] = g
		selected = append(selected, selectedTest{test: t, prev: prev, group: g})
	}
	return selected, groups
}

func testGroup(t *graph.Test, identity caseIdentity) *Group {
	return &Group{Incomplete: t.Incomplete(), openRow: identity.open, Test: t.Name, Language: t.Lang, Declaration: t.Span, Checks: t.CheckCount(), Reasons: t.Reasons}
}

func testLabel(name string, number int) string {
	if name == "" {
		name = "anonymous"
	}
	if number > 1 {
		name += fmt.Sprintf(" #%d", number)
	}
	return name
}

// count adds a test to the numbers of the run.
func (r *Report) count(t *graph.Test) {
	r.Run.Tests++
	r.Run.Languages[t.Lang]++
	if t.Skipped {
		r.Run.Skipped++
	}
	if t.Incomplete() {
		r.Run.Unresolved++
		r.Run.Unknowns.Extents[t.Widest().String()]++
		for _, cause := range t.Reasons {
			r.Run.Unknowns.Causes[cause]++
		}
	}
	if t.CheckCount() == 0 && !t.Skipped {
		r.Run.Unrecognized++
	}
	r.Run.Checks += t.CheckCount()
}

func (r *Report) evaluateTest(p *query.Plan, o Options, tests []*graph.Test, t *graph.Test, g *Group, visits *query.Visits) {
	r.guarded("evaluating the test", func() {
		if !t.Skipped {
			a := newArena()
			a.fileTests = tests
			root := a.wrap(t)
			result, ok := p.EvalWithin("test", fields{"test": root}, a.fact, visits)
			if !ok {
				return
			}
			r.collect(g, a, result)
			if o.Diagnostics {
				g.trace = a.operationTrace(t, g)
			}
		}
	}, t)
}

func (r *Report) evaluateTests(p *query.Plan, o Options, current, old *snapshot, tests []*graph.Test, prior priorEvidence, selected []selectedTest) {
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		r.evaluateTest(p, o, tests, t, g, nil)
		r.guarded("comparing the revisions", func() {
			if prev != nil && !old.bad[prev.Path] && !current.bad[t.Path] {
				if !prev.Incomplete() && t.Incomplete() {
					r.NewlyUnresolved = append(r.NewlyUnresolved, UnresolvedChange{
						Test:    g.Test,
						Span:    g.Declaration,
						Reasons: slices.Clone(t.Reasons),
					})
				}
				a := newArena()
				if change, known := a.delta(prev, t); !known {
					if p.UsesScope("change") {
						r.undecided(1, query.Gap{Rule: "change", Name: "what the revision changed"})
					}
				} else if change != nil {
					r.collect(g, a, p.Eval("change", a.revision(change), a.fact))
				}
			} else if g.AmbiguousBase {
				g.Reasons = append(g.Reasons, "unpaired declaration")
			}
		}, t)
	}
	if len(prior.tests) > 0 {
		r.compareBase(p, o, fileAt(r, current, tests), old, prior, selected)
	}
}

func (r *Report) collectGroups(o Options, selected []selectedTest) {
	for _, item := range selected {
		r.guarded("reporting the test", func() {
			r.include(item.group, item.test.DeclarationHash)
			if o.Diagnostics {
				r.Diagnostics = append(r.Diagnostics, diagnostic(item.group, item.test))
			}
		}, item.test)
	}
}

func (r *Report) cut(g *Group, c query.Cut) {
	r.Run.Truncated++
	if g.pending != nil {
		g.pending.cuts = append(g.pending.cuts, c.Limit)
	} else {
		r.Run.addCut(c.Limit, g.Declaration, g.ID)
	}
	r.explainCut(g, c)
}

func (r *Report) explainCut(g *Group, c query.Cut) {
	reason := c.String()
	g.because(reason, string(c.Limit))
	if c.Limit.OmitsAnswers() && g.gates(c.Rule) {
		rule := c.Rule.ID
		c.Rule = nil
		r.Run.GateCuts = append(r.Run.GateCuts, Notice{g.Declaration.Path, g.Declaration.Line, rule, c.String()})
		return
	}
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", display.Path(g.Declaration.Path), g.Declaration.Line, reason))
}
func assignFindingOrdinals(hash [32]byte, findings []Finding) {
	slices.SortStableFunc(findings, func(a, b Finding) int {
		if a.Rule.ID != b.Rule.ID {
			return strings.Compare(a.Rule.ID, b.Rule.ID)
		}
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Start != b.Span.Start {
			return a.Span.Start - b.Span.Start
		}
		if a.Span.End != b.Span.End {
			return a.Span.End - b.Span.End
		}
		return strings.Compare(a.Evidence, b.Evidence)
	})
	counts := map[string]int{}
	for i := range findings {
		counts[findings[i].ID]++
	}
	seenID := map[string]int{}
	for i := range findings {
		base := findings[i].ID
		ord := seenID[base]
		seenID[base] = ord + 1
		// Stable inputs compare by multiplicity. Unread inputs also
		// require unchanged syntax and the same occurrence.
		if counts[base] > 1 || findings[i].unkeyed {
			position := fmt.Sprintf("%d/%d", ord, counts[base])
			findings[i].ID = digest(base, string(hash[:]), position)
			if findings[i].unkeyed {
				findings[i].key.inputs = digest("unkeyed", string(hash[:]), position)
			}
		}
	}
}

func (r *Report) include(g *Group, hash [32]byte) {
	// Assign deterministic source-order ordinals when a declaration has multiple
	// findings of the same rule with identical binding keys.
	assignFindingOrdinals(hash, g.Findings)
	for i := range g.Findings {
		f := &g.Findings[i]
		f.BaseUnknown = r.BaseUnknown(g, f.ID)
		f.subject = nil
	}

	var before string
	for i := range g.Findings {
		before = higher(before, g.Findings[i].Rule.Severity)
		g.Severity = higher(g.Severity, g.Findings[i].Rule.Severity)
	}
	if before != "" {
		r.Run.Before[before]++
	}
	if len(g.Findings) == 0 {
		return
	}
	// Withhold generated recommendations for incomplete declarations while
	// keeping independent local findings visible.
	if !g.Incomplete {
		for i := range g.Findings {
			populateRecommendation(&g.Findings[i])
		}
	}
	slices.SortStableFunc(g.Findings, func(a, b Finding) int {
		if a.Rule.Severity != b.Rule.Severity {
			return levels[b.Rule.Severity] - levels[a.Rule.Severity]
		}
		if a.Rule.ID == b.Rule.ID {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Rule.ID, b.Rule.ID)
	})
	r.Groups = append(r.Groups, g)
}

func (r *Report) sortGroups(o Options) {
	slices.SortStableFunc(r.Groups, func(a, b *Group) int {
		if o.OrderByClaim {
			if o.Base != "" {
				if ta, tb := r.groupChangeTier(a), r.groupChangeTier(b); ta != tb {
					return ta - tb
				}
			}
			if ra, rb := GroupClaimRank(a), GroupClaimRank(b); ra != rb {
				return ra - rb
			}
		}
		if a.Severity != b.Severity {
			return levels[b.Severity] - levels[a.Severity]
		}
		if a.Declaration.Path != b.Declaration.Path {
			return strings.Compare(a.Declaration.Path, b.Declaration.Path)
		}
		return a.Declaration.Start - b.Declaration.Start
	})
}

func (r *Report) applyPresentationFilters(o Options) {
	if o.Explain == "" && len(o.Rules) == 0 && o.Severity == "low" {
		return
	}
	kept := make([]*Group, 0, len(r.Groups))
	for _, g := range r.Groups {
		var sev string
		var filtered []Finding
		for _, f := range g.Findings {
			if o.Explain != "" {
				if f.ID != o.Explain {
					continue
				}
			} else if len(o.Rules) != 0 {
				if !slices.Contains(o.Rules, f.Rule.ID) {
					continue
				}
			}
			sev = higher(sev, f.Rule.Severity)
			filtered = append(filtered, f)
		}
		g.Findings = filtered
		g.Severity = sev
		if g.Severity == "" || levels[g.Severity] < levels[o.Severity] {
			continue
		}
		kept = append(kept, g)
	}
	r.Groups = kept
}

// changeReason says how a test differs from the one it is paired with. Without
// a difference in its own text or its facts it is empty.
func (p priorEvidence) changeReason(a, b *snapshot, old, t *graph.Test, ambiguous bool) string {
	fileChanged := a.files[t.Path] != b.files[t.Path] || a.bad[t.Path] != b.bad[t.Path]
	unread := a.bad[t.Path] || b.bad[t.Path]
	switch {
	case old == nil && (ambiguous || unread):
		return "ambiguous"
	case old == nil && p.unmatched[t] != "":
		return p.unmatched[t]
	case old == nil && !fileChanged:
		return "dependency"
	case old == nil:
		return "added"
	case old.DeclarationHash != t.DeclarationHash || old.Skipped != t.Skipped:
		return "modified"
	case old.Path != t.Path || !slices.Equal(old.Container, t.Container):
		return "moved"
	case !graph.SameFacts(old, t):
		return "dependency"
	case fileChanged && unread:
		return "file-only"
	}
	return ""
}
