package engine

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// maxFactCombinations bounds relational and ternary fact enumeration per
// (entity, fact) pair so large declarations finish promptly with explicit
// truncation markers while keeping --entity/--fact filtering invariant.
const maxFactCombinations = 256

// FactEntry is one evaluated fact on an entity.
type FactEntry struct {
	Name  string      `json:"name"`
	Arg   string      `json:"arg,omitempty"`
	Truth query.Truth `json:"truth"`
}

// UnknownEntry records a limitation observed while lowering the test.
type UnknownEntry struct {
	Reason string     `json:"reason"`
	Extent string     `json:"extent,omitempty"`
	Call   string     `json:"call,omitempty"`
	Span   graph.Span `json:"span"`
}

// EntityFacts holds all evaluated facts and attributed unknowns for one lowered entity in a test.
type EntityFacts struct {
	Kind           string         `json:"kind"`
	Index          int            `json:"index"`
	Label          string         `json:"label"`
	Role           string         `json:"role,omitempty"`
	Signature      string         `json:"signature,omitempty"`
	Operands       []string       `json:"operands,omitempty"`
	Span           graph.Span     `json:"span"`
	Facts          []FactEntry    `json:"facts"`
	Unknowns       []UnknownEntry `json:"unknowns,omitempty"`
	Truncated      bool           `json:"truncated,omitempty"`
	TruncatedFacts []string       `json:"truncated_facts,omitempty"`
}

// FactReport is the complete fact view of one test declaration.
type FactReport struct {
	Path      string         `json:"path"`
	Test      string         `json:"test"`
	Language  string         `json:"language"`
	Span      graph.Span     `json:"span"`
	Entities  []EntityFacts  `json:"entities"`
	Unknowns  []UnknownEntry `json:"unknowns,omitempty"`
	Truncated bool           `json:"truncated,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
}

type inspectItem struct {
	kind  string
	index int
	ref   string
	node  *query.Node
	raw   any
	owner *graph.Operation
}

var inspectableKinds = map[string]bool{
	"Test": true, "Check": true, "Operation": true, "Value": true, "Path": true, "Loop": true, "Unknown": true, "Effect": true, "ConstraintObservation": true,
}

type factSelection struct {
	reg    query.Registry
	entity string
	names  []string
}

func selectFacts(entity, fact string) (*factSelection, error) {
	s := &factSelection{entity: entity, reg: Registry()}
	if entity != "" {
		kinds := slices.Sorted(maps.Keys(inspectableKinds))
		if !slices.ContainsFunc(kinds, func(k string) bool { return strings.EqualFold(k, entity) }) {
			return nil, fmt.Errorf("unknown entity %q (choose %s)", entity, strings.Join(kinds, ", "))
		}
	}
	if fact == "" {
		s.names = slices.Sorted(maps.Keys(s.reg.Facts))
		return s, nil
	}
	sig := s.reg.Facts[fact]
	if len(sig) == 0 {
		return nil, fmt.Errorf("unknown fact %q", fact)
	}
	if !inspectableKinds[sig[0]] {
		return nil, fmt.Errorf("fact %q cannot be inspected on a declaration", fact)
	}
	if entity != "" && !strings.EqualFold(sig[0], entity) {
		return nil, fmt.Errorf("fact %q requires --entity %s", fact, sig[0])
	}
	s.names = []string{fact}
	return s, nil
}

// InspectFacts evaluates registered facts on one declaration and explains its gaps.
func InspectFacts(o Options, target, entityFilter, factFilter string) (*FactReport, error) {
	return inspectFactsWithStorage(o, target, entityFilter, factFilter, newScanStorage())
}

func inspectFactsWithStorage(o Options, target, entityFilter, factFilter string, storage *syntax.Storage) (*FactReport, error) {
	s, err := selectFacts(entityFilter, factFilter)
	if err != nil {
		return nil, err
	}
	return s.inspect(o, target, nil, storage)
}

func parseInspectTarget(target string) (string, string, error) {
	filePath, testName, ok := strings.Cut(target, "::")
	if !ok || filePath == "" || testName == "" {
		return "", "", fmt.Errorf("expected PATH::TEST, got %q", target)
	}
	return filepath.ToSlash(filepath.Clean(filePath)), testName, nil
}

func (s *factSelection) inspect(o Options, target string, observe func(FactBucket, FactRef), storage *syntax.Storage) (*FactReport, error) {
	filePath, testName, err := parseInspectTarget(target)
	if err != nil {
		return nil, err
	}
	match, _, err := inspectedTestWithStorage(o, filePath, testName, storage)
	if err != nil {
		return nil, err
	}
	return s.inspectMatch(filePath, testName, match, observe), nil
}

func (s *factSelection) inspectMatch(filePath, testName string, match *graph.Test, observe func(FactBucket, FactRef)) *FactReport {
	a := newArena()
	testNode := a.wrap(match)

	rep := &FactReport{
		Path:     filePath,
		Test:     testName,
		Language: match.Lang,
		Span:     match.Span,
	}
	var values map[*graph.Value]string
	if observe == nil {
		for _, u := range a.unknowns(match) {
			rep.Unknowns = append(rep.Unknowns, unknownEntryFrom(u))
		}
		values = make(map[*graph.Value]string)
	}

	// A filter restricts subjects only. Relational arguments can be any kind.
	var subjects []string
	byKind := map[string][]inspectItem{}
	register := func(kind string, i int, raw any, owner *graph.Operation) {
		item := inspectItem{kind: kind, index: i, raw: raw, node: a.wrap(raw), owner: owner, ref: fmt.Sprintf("%s#%d", kind, i)}
		if v, ok := raw.(*graph.Value); ok && values != nil {
			values[v] = item.ref
		}
		if len(byKind[kind]) == 0 && (s.entity == "" || strings.EqualFold(s.entity, kind)) {
			subjects = append(subjects, kind)
		}
		byKind[kind] = append(byKind[kind], item)
	}
	register("Test", 0, match, nil)
	for i, c := range match.Checks {
		register("Check", i, c, nil)
	}
	for i, op := range match.Operations {
		register("Operation", i, op, nil)
	}
	for i, v := range match.Values {
		register("Value", i, v, nil)
	}
	for i, p := range modeledPaths(match) {
		register("Path", i, p, nil)
	}
	for i, l := range match.Loops {
		register("Loop", i, l, nil)
	}
	for i, u := range match.Unknowns {
		if u != nil {
			register("Unknown", i, u, nil)
		}
	}
	for _, op := range match.Operations {
		for _, e := range op.Effects {
			register("Effect", len(byKind["Effect"]), e, op)
		}
	}
	if nodes, ok := testNode.Fields["constraints"].([]*node); ok {
		for i, n := range nodes {
			if co, ok := n.Data.(*constraintObservation); ok && co != nil {
				register("ConstraintObservation", i, co, co.operation)
			}
		}
	}
	for _, kind := range subjects {
		for _, item := range byKind[kind] {
			var ef EntityFacts
			if observe == nil {
				ef = item.describe(a, match, values)
			}
			for _, fname := range s.names {
				sig := s.reg.Facts[fname]
				if len(sig) == 0 || sig[0] != item.kind {
					continue
				}
				emit := func(tr query.Truth, choice string, refs ...string) {
					if observe != nil {
						observe(FactBucket{item.kind, fname, choice, tr}, FactRef{item.ref, refs})
						return
					}
					if choice != "" {
						refs = append(refs, choice)
					}
					ef.Facts = append(ef.Facts, FactEntry{Name: fname, Arg: strings.Join(refs, ", "), Truth: tr})
				}
				capAt := func(total int) int {
					if total > maxFactCombinations {
						if observe == nil {
							ef.Truncated = true
							ef.TruncatedFacts = append(ef.TruncatedFacts, fname)
						}
						rep.Truncated = true
						rep.Warnings = append(rep.Warnings, fmt.Sprintf("truncated: %s %s capped at %d of %d combinations", item.ref, fname, maxFactCombinations, total))
					}
					return min(total, maxFactCombinations)
				}
				switch len(sig) {
				case 1:
					emit(a.fact(fname, []any{item.node}), "")
				case 2:
					if choices, ok := s.reg.Choices[sig[1]]; ok {
						for _, ch := range choices {
							emit(a.fact(fname, []any{item.node, ch}), ch)
						}
					} else {
						targets := byKind[sig[1]]
						for _, tgt := range targets[:capAt(len(targets))] {
							emit(a.fact(fname, []any{item.node, tgt.node}), "", tgt.ref)
						}
					}
				case 3:
					targets := byKind[sig[1]]
					if choices, ok := s.reg.Choices[sig[2]]; ok {
						for i := range capAt(len(targets) * len(choices)) {
							tgt, ch := targets[i/len(choices)], choices[i%len(choices)]
							emit(a.fact(fname, []any{item.node, tgt.node, ch}), ch, tgt.ref)
						}
					} else {
						others := byKind[sig[2]]
						for i := range capAt(len(targets) * len(others)) {
							l, r := targets[i/len(others)], others[i%len(others)]
							emit(a.fact(fname, []any{item.node, l.node, r.node}), "", l.ref, r.ref)
						}
					}
				}
			}
			if observe == nil {
				rep.Entities = append(rep.Entities, ef)
			}
		}
	}
	return rep
}

func (item inspectItem) describe(a *arena, t *graph.Test, values map[*graph.Value]string) EntityFacts {
	e := EntityFacts{Kind: item.kind, Index: item.index, Unknowns: attributeEntityUnknowns(a, t, item)}
	switch v := item.raw.(type) {
	case *graph.Test:
		e.Label, e.Role, e.Signature, e.Span = t.Name, "test", t.Name, t.Span
	case *graph.Check:
		e.Label, e.Role, e.Signature, e.Span = clip(v.Expr), checkRole(v), checkSignature(v), v.Span
		for _, op := range v.Operands {
			e.Operands = append(e.Operands, values[op])
		}
	case *graph.Operation:
		e.Label, e.Role, e.Signature, e.Span = clip(v.Name), operationRole(v), operationSignature(v), v.Span
	case *graph.Value:
		e.Label, e.Role, e.Signature, e.Span = valueLabel(v), valueRole(t, v), valueSignature(v), v.Span
	case *graph.Path:
		e.Label, e.Role, e.Signature, e.Span = pathLabel(item.index, v), pathRole(v), pathSignature(v), pathSpan(t, v)
	case *graph.Loop:
		e.Label, e.Role, e.Signature, e.Span = loopLabel(item.index, v), loopRole(v), loopSignature(v), v.Span
	case *graph.Unknown:
		e.Label, e.Role, e.Signature, e.Span = clip(v.Reason), v.Extent.String(), v.Extent.String()+":"+v.Reason, v.Site
	case *graph.Effect:
		e.Label, e.Role, e.Signature, e.Span = effectLabel(v), "write", effectSignature(v, item.owner), v.Span
		if e.Span.Line == 0 {
			e.Span = item.owner.Span
		}
	case *constraintObservation:
		e.Label, e.Role, e.Signature, e.Span = constraintObservationLabel(v), v.kind, constraintObservationSignature(v), t.Span
		if v.check != nil && v.check.Span.Line > 0 {
			e.Span = v.check.Span
		} else if v.operation != nil && v.operation.Span.Line > 0 {
			e.Span = v.operation.Span
		}
	}
	return e
}

func inspectedTest(o Options, filePath, testName string) (*graph.Test, []*graph.Test, error) {
	return inspectedTestWithStorage(o, filePath, testName, newScanStorage())
}

func inspectedSnapshot(o Options, paths []string, storage *syntax.Storage) (*snapshot, error) {
	conventions := o.Frameworks
	if conventions == nil {
		conventions = frameworks.Builtin()
	}
	snap, err := snapshotOfIn(o.Dir, "", paths, o.Workers, conventions, nil, storage)
	if err != nil {
		return nil, err
	}
	snap.discover(snap.index.Open(), graph.FileLimit, false)
	return snap, nil
}

func inspectedTestInSnapshot(snap *snapshot, lowered map[string][]*graph.Test, filePath, testName string) (*graph.Test, []*graph.Test, error) {
	if _, exists := snap.files[filePath]; !exists {
		return nil, nil, fmt.Errorf("file %q not found in tracked sources", filePath)
	}
	if reason := snap.unread[filePath]; reason != "" {
		return nil, nil, notAnalyzed(filePath, reason)
	}
	tests, ok := lowered[filePath]
	if !ok {
		var err error
		tests, err = snap.lower(filePath)
		if errors.Is(err, graph.ErrFileLimit) {
			return nil, nil, notAnalyzed(filePath, err.Error())
		}
		if err != nil {
			return nil, nil, err
		}
		if err := scannerFailure(snap.failed()); err != nil {
			return nil, nil, err
		}
		if lowered != nil {
			lowered[filePath] = tests
		}
	}
	match, err := findTestByName(tests, testName)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", filePath, err)
	}
	if match == nil {
		return nil, nil, fmt.Errorf("test %q not found in %s", testName, filePath)
	}
	return match, tests, nil
}

func inspectedTestWithStorage(o Options, filePath, testName string, storage *syntax.Storage) (*graph.Test, []*graph.Test, error) {
	snap, err := inspectedSnapshot(o, []string{filePath}, storage)
	if err != nil {
		return nil, nil, err
	}
	return inspectedTestInSnapshot(snap, nil, filePath, testName)
}

func notAnalyzed(filePath, reason string) error {
	return fmt.Errorf("file %q was not analyzed: %s", filePath, stripPathPrefix(filePath, reason))
}

// Use the scan label. A literal title can collide with a numbered label.
func findTestByName(tests []*graph.Test, want string) (*graph.Test, error) {
	counts := map[string]int{}
	var match *graph.Test
	for _, t := range tests {
		key := scopedKey(t, t.Name)
		counts[key]++
		if testLabel(t.Name, counts[key]) != want {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("ambiguous test label %q", want)
		}
		match = t
	}
	return match, nil
}

func attributeEntityUnknowns(a *arena, match *graph.Test, item inspectItem) []UnknownEntry {
	if _, gap := item.raw.(*graph.Unknown); gap {
		return nil // The subject itself describes this gap.
	}
	unknowns := a.unknowns(match)
	var out []UnknownEntry
	seen := map[UnknownEntry]bool{}
	add := func(u *graph.Unknown) {
		e := unknownEntryFrom(u)
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	addEntry := func(e UnknownEntry) {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for i, u := range unknowns {
		switch v := item.raw.(type) {
		case *graph.Test:
			if hidesCall(u) {
				add(u)
			}
		case *graph.Operation:
			if u.Call == v || u.Extent == graph.DeclarationExtent || (v.Unknown && u.Site == v.Span) {
				add(u)
			}
			if info := a.insights(match)[v]; info != nil && info.heldOpenBy(i, u) {
				add(u)
			}
		case *graph.Value:
			if valueAffectedByUnknown(a, v, u) {
				add(u)
			}
		case *graph.Check:
			affected := u.Extent >= graph.ConstructExtent || (v.Kind == "condition" && u.Site == v.Span)
			if !affected {
				for _, opnd := range v.Operands {
					if valueAffectedByUnknown(a, opnd, u) {
						affected = true
						break
					}
				}
			}
			if !affected {
				for _, ctrl := range v.Controls {
					if valueAffectedByUnknown(a, ctrl, u) {
						affected = true
						break
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Path:
			if (u.Call != nil && slices.Contains(v.Assumptions, u.Call)) || (v.Unknown && u.Extent >= graph.ConstructExtent) {
				add(u)
			}
		case *graph.Loop:
			affected := u.Extent >= graph.ConstructExtent || valueAffectedByUnknown(a, v.Element, u) || valueAffectedByUnknown(a, v.Guard, u)
			if !affected {
				for _, c := range v.Checks {
					for _, opnd := range c.Operands {
						if valueAffectedByUnknown(a, opnd, u) {
							affected = true
							break
						}
					}
				}
			}
			if affected {
				add(u)
			}
		case *graph.Effect:
			if (item.owner != nil && u.Call == item.owner) || valueAffectedByUnknown(a, v.Subject, u) || u.Extent == graph.DeclarationExtent {
				add(u)
			}
		case *constraintObservation:
			if (v.operation != nil && u.Call == v.operation) || valueAffectedByUnknown(a, v.result, u) || valueAffectedByUnknown(a, v.expected, u) || u.Extent >= graph.ConstructExtent {
				add(u)
			}
		}
	}
	if op, ok := item.raw.(*graph.Operation); ok {
		if info := a.insights(match)[op]; info != nil {
			for _, note := range info.reasons(op) {
				addEntry(note)
			}
		}
	}
	return out
}

func valueAffectedByUnknown(a *arena, v *graph.Value, u *graph.Unknown) bool {
	if v == nil || u == nil {
		return false
	}
	if v.Origin != nil && u.Call != nil && v.Origin == u.Call {
		return true
	}
	if u.Extent >= graph.ConstructExtent {
		return v.Unknown
	}
	return a.unknownReaches(u, v) == query.True
}

func checkRole(c *graph.Check) string {
	if c.Kind == "condition" {
		return "condition"
	}
	return observationKind(c)
}

func checkSignature(c *graph.Check) string {
	if len(c.Operands) == 0 {
		return ""
	}
	return valueRootKey(c.Operands[0], 0)
}

func valueRootKey(v *graph.Value, depth int) string {
	if v == nil || depth > 8 {
		return ""
	}
	if v.Kind != "function" && v.Name != "" {
		return "var:" + v.Name
	}
	if v.Origin != nil {
		if s := operationSignature(v.Origin); s != "" {
			return "origin:" + s
		}
	}
	for _, d := range deps(v) {
		if k := valueRootKey(d, depth+1); k != "" {
			return k
		}
	}
	return ""
}

func operationRole(op *graph.Operation) string {
	if op.Setup {
		return "setup"
	}
	if op.Production {
		return "production"
	}
	return "call"
}

func operationSignature(op *graph.Operation) string {
	if op.Target != "" {
		return op.Target
	}
	return op.Name
}

func valueLabel(v *graph.Value) string {
	if v.Raw != "" {
		return clip(v.Raw)
	}
	if v.Kind != "function" && v.Name != "" {
		return clip(v.Name)
	}
	return v.Kind
}

func valueRole(t *graph.Test, v *graph.Value) string {
	if slices.ContainsFunc(t.Parameters, func(p graph.Parameter) bool { return p.Value == v || p.Key == v }) {
		return "parameter"
	}
	if v.Origin != nil {
		return "result"
	}
	for _, c := range t.Checks {
		if len(c.Operands) > 0 && c.Operands[0] == v {
			return "subject"
		}
		if len(c.Operands) > 1 && c.Operands[1] == v {
			return "expected"
		}
	}
	for _, op := range t.Operations {
		if slices.Contains(op.Arguments, v) {
			return "argument"
		}
	}
	if _, ok := literal(v); ok {
		return "literal"
	}
	return v.Kind
}

func valueSignature(v *graph.Value) string {
	var parts []string
	if v.Kind != "function" && v.Name != "" {
		parts = append(parts, "name="+v.Name)
	}
	if v.Origin != nil {
		if s := operationSignature(v.Origin); s != "" {
			parts = append(parts, "origin="+s)
		}
	}
	if len(parts) == 0 && v.Kind != "" {
		parts = append(parts, "kind="+v.Kind)
	}
	return strings.Join(parts, ";")
}

func pathLabel(i int, p *graph.Path) string {
	if p.Guard != nil && p.Guard.Raw != "" {
		return fmt.Sprintf("path#%d(%s)", i, clip(p.Guard.Raw))
	}
	return fmt.Sprintf("path#%d", i)
}

func pathRole(p *graph.Path) string {
	switch {
	case p.HasCaughtFailure():
		return "caught_failure"
	case p.InRegion("handler"):
		return "handler_path"
	case p.HasExit("return"):
		return "early_return"
	case p.InRegion("branch"):
		return "conditional"
	case p.IsSuccessful():
		return "successful"
	default:
		return "path"
	}
}

func pathSignature(p *graph.Path) string {
	if p.Guard != nil && p.Guard.Raw != "" {
		return pathRole(p) + ":" + clip(p.Guard.Raw)
	}
	return pathRole(p)
}

func pathSpan(t *graph.Test, p *graph.Path) graph.Span {
	if len(p.Steps) > 0 {
		return p.Steps[0]
	}
	return t.Span
}

func loopLabel(i int, l *graph.Loop) string {
	if l.Element != nil && l.Element.Name != "" {
		return fmt.Sprintf("loop#%d(%s)", i, clip(l.Element.Name))
	}
	return fmt.Sprintf("loop#%d", i)
}

func loopRole(l *graph.Loop) string {
	if l.Items {
		return "items"
	}
	return "loop"
}

func loopSignature(l *graph.Loop) string {
	if l.Element != nil {
		return valueRootKey(l.Element, 0)
	}
	return ""
}

func effectLabel(e *graph.Effect) string {
	if e.Subject != nil && valueLabel(e.Subject) != "" {
		return fmt.Sprintf("write(%s)", valueLabel(e.Subject))
	}
	return "write"
}

func effectSignature(e *graph.Effect, owner *graph.Operation) string {
	var parts []string
	if e.Subject != nil {
		if k := valueRootKey(e.Subject, 0); k != "" {
			parts = append(parts, "subject="+k)
		}
	}
	if owner != nil {
		if s := operationSignature(owner); s != "" {
			parts = append(parts, "op="+s)
		}
	}
	return strings.Join(parts, ";")
}

func constraintObservationLabel(co *constraintObservation) string {
	if co.check != nil && co.check.Expr != "" {
		return clip(co.check.Expr)
	}
	if co.result != nil {
		return fmt.Sprintf("%s(%s)", co.kind, valueLabel(co.result))
	}
	return co.kind
}

func constraintObservationSignature(co *constraintObservation) string {
	var parts []string
	if co.operation != nil {
		if s := operationSignature(co.operation); s != "" {
			parts = append(parts, "op="+s)
		}
	}
	if co.result != nil {
		if k := valueRootKey(co.result, 0); k != "" {
			parts = append(parts, "res="+k)
		}
	}
	return strings.Join(parts, ";")
}
